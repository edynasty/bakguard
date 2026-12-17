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

type ompPreToolInput struct {
	ToolName string          `json:"toolName"`
	Input    json.RawMessage `json:"input"`
}

type ompPreToolBlockOutput struct {
	Block  bool   `json:"block"`
	Reason string `json:"reason"`
}

// EvalPreTool evaluates a PreToolUse hook payload from stdin for the given harness
// ("antigravity", "claude", or "omp") and returns the exact JSON decision bytes.
func EvalPreTool(harness string, stdin io.Reader) ([]byte, error) {
	norm := strings.ToLower(strings.TrimSpace(harness))
	switch norm {
	case "antigravity", "claude", "omp":
	default:
		return nil, fmt.Errorf("unsupported hook harness %q (expected antigravity, claude, or omp)", harness)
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
	case "omp":
		return evalOMP(raw)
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

func evalOMP(raw []byte) ([]byte, error) {
	var in ompPreToolInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("parse omp tool_call input: %w", err)
	}

	toolName := strings.ToLower(strings.TrimSpace(in.ToolName))
	input := bytes.TrimSpace(in.Input)
	if toolName == "" || len(input) == 0 || bytes.Equal(input, []byte("null")) {
		return allowOutput("omp")
	}

	var denyReason string
	switch toolName {
	case "write", "edit", "patch", "multi_edit":
		var a struct {
			Path     string `json:"path"`
			FilePath string `json:"file_path"`
			Edits    []struct {
				Path string `json:"path"`
			} `json:"edits"`
		}
		if err := json.Unmarshal(input, &a); err == nil {
			target := a.Path
			if target == "" {
				target = a.FilePath
			}
			denyReason = checkLegacyTargetPath(target)
			if denyReason == "" {
				for _, ed := range a.Edits {
					if r := checkLegacyTargetPath(ed.Path); r != "" {
						denyReason = r
						break
					}
				}
			}
		}
	case "bash":
		var a struct {
			Command string `json:"command"`
		}
		if err := json.Unmarshal(input, &a); err == nil {
			denyReason = checkLegacyShellCommand(a.Command)
		}
	}

	if denyReason != "" {
		return json.Marshal(ompPreToolBlockOutput{
			Block:  true,
			Reason: denyReason,
		})
	}
	return allowOutput("omp")
}

func allowOutput(harness string) ([]byte, error) {
	if harness == "claude" || harness == "omp" {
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
	text      string
	quoted    bool
	isRedirOp bool
}

func splitShellSegments(s string) []string {
	var segments []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	escaped := false

	flush := func() {
		if seg := strings.TrimSpace(cur.String()); seg != "" {
			segments = append(segments, seg)
		}
		cur.Reset()
	}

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
			switch c {
			case ';', '\n', '(', ')':
				flush()
				continue
			case '|':
				if i > 0 && s[i-1] == '>' {
					// `>|` noclobber redirection operator, not a pipe.
					cur.WriteByte(c)
					continue
				}
				flush()
				if i+1 < len(s) && s[i+1] == '|' {
					i++
				}
				continue
			case '&':
				if i+1 < len(s) && s[i+1] == '&' {
					flush()
					i++
					continue
				}
				if (i+1 < len(s) && s[i+1] == '>') || (i > 0 && s[i-1] == '>') {
					// `&>`, `&>>`, `>&`, `2>&1` redirection syntax, not background `&`.
					cur.WriteByte(c)
					continue
				}
				flush()
				continue
			}
		}
		cur.WriteByte(c)
	}
	flush()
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
		if !inSingle && !inDouble {
			if unicode.IsSpace(rune(c)) {
				flush()
				continue
			}
			if c == '&' && i+1 < len(seg) && seg[i+1] == '>' {
				flush()
				op := "&>"
				i++
				if i+1 < len(seg) && seg[i+1] == '>' {
					op = "&>>"
					i++
				}
				tokens = append(tokens, shellToken{text: op, isRedirOp: true})
				continue
			}
			if c == '>' {
				fdPrefix := ""
				if hasToken && !wasQuoted && isAllDigits(cur.String()) {
					fdPrefix = cur.String()
					cur.Reset()
					hasToken = false
					wasQuoted = false
				} else {
					flush()
				}
				op := fdPrefix + ">"
				if i+1 < len(seg) && seg[i+1] == '>' {
					op += ">"
					i++
				} else if i+1 < len(seg) && seg[i+1] == '|' {
					op += "|"
					i++
				} else if i+1 < len(seg) && seg[i+1] == '&' {
					op += "&"
					i++
				}
				tokens = append(tokens, shellToken{text: op, isRedirOp: true})
				continue
			}
		}
		cur.WriteByte(c)
		hasToken = true
	}
	flush()
	return tokens
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func checkShellSegment(seg string, depth int) string {
	tokens := tokenizeShellSegment(seg)
	if len(tokens) == 0 {
		return ""
	}

	// Collect redirection targets and separate command tokens.
	var cmdTokens []shellToken
	var redirTargets []string
	expectRedirTarget := false

	for _, tok := range tokens {
		if expectRedirTarget {
			if !tok.isRedirOp {
				redirTargets = append(redirTargets, tok.text)
			}
			expectRedirTarget = false
			if !tok.isRedirOp {
				continue
			}
		}
		if tok.isRedirOp {
			expectRedirTarget = true
			continue
		}
		cmdTokens = append(cmdTokens, tok)
	}

	// Check shell redirections (e.g. `> foo.bak`, `>'foo.bak'`, `a>a.bak`) regardless of command.
	for _, target := range redirTargets {
		if r := checkLegacyTargetPath(target); r != "" {
			return r
		}
	}

	// Strip unquoted brace grouping tokens (`{ ... }`).
	for len(cmdTokens) > 0 && !cmdTokens[0].quoted && cmdTokens[0].text == "{" {
		cmdTokens = cmdTokens[1:]
	}
	for len(cmdTokens) > 0 && !cmdTokens[len(cmdTokens)-1].quoted && cmdTokens[len(cmdTokens)-1].text == "}" {
		cmdTokens = cmdTokens[:len(cmdTokens)-1]
	}

	// Skip leading env assignments and wrapper commands/flags (sudo, env, command, nice, nohup).
	idx := 0
	for idx < len(cmdTokens) {
		t := cmdTokens[idx].text
		if isEnvAssignment(t) {
			idx++
			continue
		}
		base := filepath.Base(t)
		switch base {
		case "sudo":
			idx = skipSudoFlags(cmdTokens, idx+1)
			continue
		case "env":
			var splitScript string
			idx, splitScript = skipEnvFlags(cmdTokens, idx+1)
			if splitScript != "" {
				if r := checkLegacyShellCommandDepth(splitScript, depth+1); r != "" {
					return r
				}
			}
			continue
		case "nice":
			idx = skipNiceFlags(cmdTokens, idx+1)
			continue
		case "command":
			idx = skipSimpleWrapperFlags(cmdTokens, idx+1)
			continue
		case "nohup", "builtin", "time":
			idx++
			continue
		}
		break
	}
	if idx >= len(cmdTokens) {
		return ""
	}

	execBase := filepath.Base(cmdTokens[idx].text)
	if execBase == "bakguard" {
		return ""
	}

	args := make([]string, 0, len(cmdTokens)-(idx+1))
	for _, tok := range cmdTokens[idx+1:] {
		args = append(args, tok.text)
	}
	switch execBase {
	case "cp", "mv", "install":
		posArgs, targetDir := extractPositionalArgs(args, true)
		if targetDir != "" {
			if r := checkLegacyTargetPath(targetDir); r != "" {
				return r
			}
		} else if len(posArgs) >= 2 {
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

func skipSudoFlags(tokens []shellToken, start int) int {
	for i := start; i < len(tokens); i++ {
		a := tokens[i].text
		if a == "--" {
			return i + 1
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			return i
		}
		switch a {
		case "-u", "-g", "-h", "-p", "-r", "-t", "-C", "-D", "-R", "-T", "-U",
			"--user", "--group", "--host", "--prompt", "--role", "--type",
			"--close-from", "--chdir", "--chroot", "--command-timeout", "--other-user":
			if i+1 < len(tokens) {
				i++
			}
		}
	}
	return len(tokens)
}

func skipEnvFlags(tokens []shellToken, start int) (int, string) {
	for i := start; i < len(tokens); i++ {
		a := tokens[i].text
		if a == "--" {
			return i + 1, ""
		}
		if isEnvAssignment(a) {
			continue
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			return i, ""
		}
		if a == "-S" || a == "--split-string" {
			if i+1 < len(tokens) {
				return len(tokens), tokens[i+1].text
			}
			return len(tokens), ""
		}
		if strings.HasPrefix(a, "--split-string=") {
			return len(tokens), strings.TrimPrefix(a, "--split-string=")
		}
		switch a {
		case "-u", "-C", "--unset", "--chdir":
			if i+1 < len(tokens) {
				i++
			}
		}
	}
	return len(tokens), ""
}

func skipNiceFlags(tokens []shellToken, start int) int {
	for i := start; i < len(tokens); i++ {
		a := tokens[i].text
		if a == "--" {
			return i + 1
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			return i
		}
		if a == "-n" || a == "--adjustment" {
			if i+1 < len(tokens) {
				i++
			}
		}
	}
	return len(tokens)
}

func skipSimpleWrapperFlags(tokens []shellToken, start int) int {
	for i := start; i < len(tokens); i++ {
		a := tokens[i].text
		if a == "--" {
			return i + 1
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			return i
		}
	}
	return len(tokens)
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
			if (a == "-t" || a == "--target-directory") && i+1 < len(args) {
				targetDir = args[i+1]
				i++
				continue
			}
			if strings.HasPrefix(a, "-t") && len(a) > 2 {
				targetDir = a[2:]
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
