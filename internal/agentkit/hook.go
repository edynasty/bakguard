package agentkit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/edynasty/bakguard/internal/policy"
)

const maxHookInputBytes = 4 << 20

type antigravityPreToolInput struct {
	ToolCall struct {
		ID   string          `json:"id"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"toolCall"`
}

type antigravityPreToolOutput struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

type claudePreToolInput struct {
	ToolName  string          `json:"tool_name"`
	ToolInput json.RawMessage `json:"tool_input"`
}

type claudeHookSpecificOutput struct {
	HookEventName            string `json:"hookEventName"`
	PermissionDecision       string `json:"permissionDecision"`
	PermissionDecisionReason string `json:"permissionDecisionReason"`
}

type claudePreToolDenyOutput struct {
	HookSpecificOutput claudeHookSpecificOutput `json:"hookSpecificOutput"`
}

// EvalPreTool evaluates a PreToolUse hook payload from stdin for the given harness
// ("antigravity" or "claude") and returns the exact JSON decision bytes.
func EvalPreTool(harness string, stdin io.Reader) ([]byte, error) {
	norm := strings.ToLower(strings.TrimSpace(harness))
	switch norm {
	case "antigravity", "claude":
	default:
		return nil, fmt.Errorf("unsupported hook harness %q (expected antigravity or claude)", harness)
	}

	var raw []byte
	if stdin != nil {
		var err error
		raw, err = io.ReadAll(io.LimitReader(stdin, maxHookInputBytes))
		if err != nil {
			return nil, fmt.Errorf("read hook stdin: %w", err)
		}
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return allowOutput(norm)
	}

	switch norm {
	case "antigravity":
		return evalAntigravity(raw)
	case "claude":
		return evalClaude(raw)
	default:
		return nil, fmt.Errorf("unsupported hook harness %q", harness)
	}
}

func evalAntigravity(raw []byte) ([]byte, error) {
	var in antigravityPreToolInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("parse antigravity PreToolUse input: %w", err)
	}

	toolName := strings.TrimSpace(in.ToolCall.Name)
	args := bytes.TrimSpace(in.ToolCall.Args)
	if toolName == "" || len(args) == 0 || bytes.Equal(args, []byte("null")) {
		return allowOutput("antigravity")
	}

	var denyReason string
	switch toolName {
	case "write_file", "edit_file":
		var a struct {
			Path string `json:"Path"`
		}
		if err := json.Unmarshal(args, &a); err == nil {
			denyReason = checkLegacyTargetPath(a.Path)
		}

	case "write_to_file", "replace_file_content", "multi_replace_file_content":
		var a struct {
			TargetFile string `json:"TargetFile"`
			Path       string `json:"Path"`
		}
		if err := json.Unmarshal(args, &a); err == nil {
			target := a.TargetFile
			if target == "" {
				target = a.Path
			}
			denyReason = checkLegacyTargetPath(target)
		}

	case "mcp_agy-fast_fast_apply_edits":
		var a struct {
			Edits []struct {
				Path string `json:"path"`
			} `json:"edits"`
		}
		if err := json.Unmarshal(args, &a); err == nil {
			for _, ed := range a.Edits {
				if r := checkLegacyTargetPath(ed.Path); r != "" {
					denyReason = r
					break
				}
			}
		}

	case "run_command":
		var a struct {
			CommandLine string `json:"CommandLine"`
			Command     string `json:"command"`
		}
		if err := json.Unmarshal(args, &a); err == nil {
			cmdLine := a.CommandLine
			if cmdLine == "" {
				cmdLine = a.Command
			}
			denyReason = checkLegacyShellCommand(cmdLine)
		}
	}

	if denyReason != "" {
		return json.Marshal(antigravityPreToolOutput{
			Decision: "deny",
			Reason:   denyReason,
		})
	}
	return allowOutput("antigravity")
}

func evalClaude(raw []byte) ([]byte, error) {
	var in claudePreToolInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("parse claude PreToolUse input: %w", err)
	}

	toolName := strings.TrimSpace(in.ToolName)
	input := bytes.TrimSpace(in.ToolInput)
	if toolName == "" || len(input) == 0 || bytes.Equal(input, []byte("null")) {
		return allowOutput("claude")
	}

	var denyReason string
	switch toolName {
	case "Write", "Edit", "MultiEdit":
		var a struct {
			FilePath string `json:"file_path"`
		}
		if err := json.Unmarshal(input, &a); err == nil {
			denyReason = checkLegacyTargetPath(a.FilePath)
		}
	case "Bash":
		var a struct {
			Command string `json:"command"`
		}
		if err := json.Unmarshal(input, &a); err == nil {
			denyReason = checkLegacyShellCommand(a.Command)
		}
	}

	if denyReason != "" {
		return json.Marshal(claudePreToolDenyOutput{
			HookSpecificOutput: claudeHookSpecificOutput{
				HookEventName:            "PreToolUse",
				PermissionDecision:       "deny",
				PermissionDecisionReason: denyReason,
			},
		})
	}
	return allowOutput("claude")
}

func allowOutput(harness string) ([]byte, error) {
	if harness == "claude" {
		return []byte("{}"), nil
	}
	return json.Marshal(antigravityPreToolOutput{Decision: "allow"})
}

func checkLegacyTargetPath(target string) string {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return ""
	}
	base := filepath.Base(trimmed)
	isLegacy, inferred := policy.IsLegacyBackupName(base)
	if !isLegacy {
		return ""
	}
	origHint := "<path>"
	if inferred != "" {
		origHint = filepath.Join(filepath.Dir(trimmed), inferred)
		if filepath.Dir(trimmed) == "." {
			origHint = inferred
		}
	}
	return fmt.Sprintf(
		"Ad-hoc backup file %q is disallowed by BakGuard policy. Run `bakguard check %q --json` and `bakguard save %q --reason \"<why>\"` instead.",
		base, origHint, origHint,
	)
}

func checkLegacyShellCommand(cmdLine string) string {
	return checkLegacyShellCommandDepth(cmdLine, 0)
}

func checkLegacyShellCommandDepth(cmdLine string, depth int) string {
	if depth > 2 {
		return ""
	}
	trimmed := strings.TrimSpace(cmdLine)
	if trimmed == "" {
		return ""
	}
	segments := splitShellSegments(trimmed)
	for _, seg := range segments {
		if reason := checkShellSegment(seg, depth); reason != "" {
			return reason
		}
	}
	return ""
}

type shellToken struct {
	text   string
	quoted bool
}

func splitShellSegments(s string) []string {
	var segments []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	escaped := false

	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			continue
		}
		if c == '\\' && !inSingle {
			cur.WriteByte(c)
			escaped = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			cur.WriteByte(c)
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			cur.WriteByte(c)
			continue
		}
		if !inSingle && !inDouble {
			if c == ';' || c == '\n' {
				if seg := strings.TrimSpace(cur.String()); seg != "" {
					segments = append(segments, seg)
				}
				cur.Reset()
				continue
			}
			if (c == '&' || c == '|') && i+1 < len(s) && s[i+1] == c {
				if seg := strings.TrimSpace(cur.String()); seg != "" {
					segments = append(segments, seg)
				}
				cur.Reset()
				i++
				continue
			}
			if c == '|' {
				if seg := strings.TrimSpace(cur.String()); seg != "" {
					segments = append(segments, seg)
				}
				cur.Reset()
				continue
			}
		}
		cur.WriteByte(c)
	}
	if seg := strings.TrimSpace(cur.String()); seg != "" {
		segments = append(segments, seg)
	}
	return segments
}

func tokenizeShellSegment(seg string) []shellToken {
	var tokens []shellToken
	var cur strings.Builder
	hasToken := false
	wasQuoted := false
	inSingle := false
	inDouble := false
	escaped := false

	flush := func() {
		if hasToken {
			tokens = append(tokens, shellToken{text: cur.String(), quoted: wasQuoted})
			cur.Reset()
			hasToken = false
			wasQuoted = false
		}
	}

	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if escaped {
			cur.WriteByte(c)
			hasToken = true
			escaped = false
			continue
		}
		if c == '\\' && !inSingle {
			escaped = true
			hasToken = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			hasToken = true
			wasQuoted = true
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			hasToken = true
			wasQuoted = true
			continue
		}
		if !inSingle && !inDouble && unicode.IsSpace(rune(c)) {
			flush()
			continue
		}
		cur.WriteByte(c)
		hasToken = true
	}
	flush()
	return tokens
}

func checkShellSegment(seg string, depth int) string {
	tokens := tokenizeShellSegment(seg)
	if len(tokens) == 0 {
		return ""
	}

	// Collect unquoted redirection targets and separate command tokens.
	var cmdTokens []string
	var redirTargets []string
	expectRedirTarget := false

	for _, tok := range tokens {
		if expectRedirTarget {
			redirTargets = append(redirTargets, tok.text)
			expectRedirTarget = false
			continue
		}
		if !tok.quoted {
			if target, hasInline, isRedir := parseRedirectToken(tok.text); isRedir {
				if hasInline {
					redirTargets = append(redirTargets, target)
				} else {
					expectRedirTarget = true
				}
				continue
			}
		}
		cmdTokens = append(cmdTokens, tok.text)
	}

	// Check shell redirections (e.g. `> foo.bak`, `>> foo.orig`) regardless of command.
	for _, target := range redirTargets {
		if r := checkLegacyTargetPath(target); r != "" {
			return r
		}
	}

	// Skip leading env assignments and wrapper commands (env, command, sudo, nice, nohup).
	idx := 0
	for idx < len(cmdTokens) {
		t := cmdTokens[idx]
		if isEnvAssignment(t) {
			idx++
			continue
		}
		base := filepath.Base(t)
		if base == "command" || base == "env" || base == "sudo" || base == "nohup" || base == "nice" || base == "builtin" {
			idx++
			continue
		}
		break
	}
	if idx >= len(cmdTokens) {
		return ""
	}

	execBase := filepath.Base(cmdTokens[idx])
	if execBase == "bakguard" {
		return ""
	}

	args := cmdTokens[idx+1:]
	switch execBase {
	case "cp", "mv", "install":
		posArgs, targetDir := extractPositionalArgs(args, true)
		if targetDir != "" {
			if r := checkLegacyTargetPath(targetDir); r != "" {
				return r
			}
		}
		if len(posArgs) >= 2 {
			dst := posArgs[len(posArgs)-1]
			if r := checkLegacyTargetPath(dst); r != "" {
				return r
			}
		}
	case "tee":
		posArgs, _ := extractPositionalArgs(args, false)
		for _, dst := range posArgs {
			if r := checkLegacyTargetPath(dst); r != "" {
				return r
			}
		}
	case "sh", "bash", "zsh":
		if script := extractShellCScript(args); script != "" {
			return checkLegacyShellCommandDepth(script, depth+1)
		}
	}
	return ""
}

func extractShellCScript(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-c" || a == "-lc" || a == "-ec" {
			if i+1 < len(args) {
				return args[i+1]
			}
			return ""
		}
	}
	return ""
}

func parseRedirectToken(tok string) (target string, hasInline bool, isRedir bool) {
	prefixes := []string{"1>>", "2>>", "&>>", "1>", "2>", "&>", ">|", ">>", ">"}
	for _, p := range prefixes {
		if tok == p {
			return "", false, true
		}
		if strings.HasPrefix(tok, p) && len(tok) > len(p) {
			return tok[len(p):], true, true
		}
	}
	return "", false, false
}

func isEnvAssignment(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	name := tok[:eq]
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (i > 0 && c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func extractPositionalArgs(args []string, supportsTargetDir bool) (pos []string, targetDir string) {
	doubleDash := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if doubleDash {
			pos = append(pos, a)
			continue
		}
		if a == "--" {
			doubleDash = true
			continue
		}
		if supportsTargetDir {
			if a == "-t" && i+1 < len(args) {
				targetDir = args[i+1]
				i++
				continue
			}
			if strings.HasPrefix(a, "--target-directory=") {
				targetDir = strings.TrimPrefix(a, "--target-directory=")
				continue
			}
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			continue
		}
		pos = append(pos, a)
	}
	return pos, targetDir
}
