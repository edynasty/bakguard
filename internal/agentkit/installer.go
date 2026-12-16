package agentkit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const antigravityHookKey = "bakguard-guardrail"

var allHarnesses = []string{"antigravity", "claude", "codex", "cursor", "opencode"}

// InstallOptions configures installing or uninstalling BakGuard agent assets.
type InstallOptions struct {
	Harness     string
	WithHook    bool
	SkipHook    bool
	DryRun      bool
	HomeDir     string
	BakguardBin string
	BackupFn    func(path string) error
}

// StatusOptions configures querying BakGuard agent asset installation status.
type StatusOptions struct {
	Harness string
	HomeDir string
}

// HarnessResult reports installed paths and actions performed for one agent harness.
type HarnessResult struct {
	Harness        string   `json:"harness"`
	RulePath       string   `json:"rule_path"`
	SkillPath      string   `json:"skill_path"`
	HookPath       string   `json:"hook_path,omitempty"`
	RuleInstalled  bool     `json:"rule_installed"`
	SkillInstalled bool     `json:"skill_installed"`
	HookInstalled  bool     `json:"hook_installed"`
	UpdatedFiles   []string `json:"updated_files,omitempty"`
	RemovedFiles   []string `json:"removed_files,omitempty"`
	BackedUpFiles  []string `json:"backed_up_files,omitempty"`
	DryRun         bool     `json:"dry_run,omitempty"`
}

// InstallResult summarizes an Install or Uninstall invocation.
type InstallResult struct {
	DryRun  bool            `json:"dry_run"`
	Results []HarnessResult `json:"results"`
}

// StatusResult summarizes current installation status across harnesses.
type StatusResult struct {
	Results []HarnessResult `json:"results"`
}

type harnessSpec struct {
	name        string
	rulePath    string
	ruleContent string
	skillPath   string
	hookPath    string
}

// Install installs BakGuard rules and skill (plus opt-in PreToolUse hook when WithHook is true).
func Install(opts InstallOptions) (*InstallResult, error) {
	specs, err := resolveHarnesses(opts.Harness, opts.HomeDir, "antigravity")
	if err != nil {
		return nil, err
	}
	bin := resolveBakguardBin(opts.BakguardBin)

	res := &InstallResult{
		DryRun:  opts.DryRun,
		Results: make([]HarnessResult, 0, len(specs)),
	}
	writtenSkills := make(map[string]bool)

	for _, sp := range specs {
		hr := HarnessResult{
			Harness:   sp.name,
			RulePath:  sp.rulePath,
			SkillPath: sp.skillPath,
			HookPath:  sp.hookPath,
			DryRun:    opts.DryRun,
		}

		if opts.DryRun {
			hr.RuleInstalled = true
			hr.SkillInstalled = true
			hr.UpdatedFiles = append(hr.UpdatedFiles, sp.rulePath)
			if !writtenSkills[sp.skillPath] {
				hr.UpdatedFiles = append(hr.UpdatedFiles, sp.skillPath)
				writtenSkills[sp.skillPath] = true
			}
			if opts.WithHook && sp.hookPath != "" {
				hr.HookInstalled = true
				hr.UpdatedFiles = append(hr.UpdatedFiles, sp.hookPath)
			} else if sp.hookPath != "" {
				hr.HookInstalled = isHookInstalled(sp.name, sp.hookPath)
			}
			res.Results = append(res.Results, hr)
			continue
		}

		if err := writeFileAtomic(sp.rulePath, []byte(sp.ruleContent), 0o644); err != nil {
			return nil, fmt.Errorf("install %s rule %q: %w", sp.name, sp.rulePath, err)
		}
		hr.RuleInstalled = true
		hr.UpdatedFiles = append(hr.UpdatedFiles, sp.rulePath)

		if !writtenSkills[sp.skillPath] {
			if err := writeFileAtomic(sp.skillPath, []byte(SkillMarkdown), 0o644); err != nil {
				return nil, fmt.Errorf("install %s skill %q: %w", sp.name, sp.skillPath, err)
			}
			hr.UpdatedFiles = append(hr.UpdatedFiles, sp.skillPath)
			writtenSkills[sp.skillPath] = true
		}
		hr.SkillInstalled = true

		if opts.WithHook && sp.hookPath != "" {
			if fileExists(sp.hookPath) && opts.BackupFn != nil {
				if err := opts.BackupFn(sp.hookPath); err != nil {
					return nil, fmt.Errorf("backup existing hook config %q: %w", sp.hookPath, err)
				}
				hr.BackedUpFiles = append(hr.BackedUpFiles, sp.hookPath)
			}
			if err := installHookConfig(sp.name, sp.hookPath, bin); err != nil {
				return nil, fmt.Errorf("install %s hook %q: %w", sp.name, sp.hookPath, err)
			}
			hr.HookInstalled = true
			hr.UpdatedFiles = append(hr.UpdatedFiles, sp.hookPath)
		} else if sp.hookPath != "" {
			hr.HookInstalled = isHookInstalled(sp.name, sp.hookPath)
		}

		res.Results = append(res.Results, hr)
	}
	return res, nil
}

// Status checks which BakGuard agent files and hooks are currently installed.
func Status(opts StatusOptions) (*StatusResult, error) {
	specs, err := resolveHarnesses(opts.Harness, opts.HomeDir, "all")
	if err != nil {
		return nil, err
	}

	res := &StatusResult{
		Results: make([]HarnessResult, 0, len(specs)),
	}
	for _, sp := range specs {
		hr := HarnessResult{
			Harness:        sp.name,
			RulePath:       sp.rulePath,
			SkillPath:      sp.skillPath,
			HookPath:       sp.hookPath,
			RuleInstalled:  fileExists(sp.rulePath),
			SkillInstalled: fileExists(sp.skillPath),
			HookInstalled:  isHookInstalled(sp.name, sp.hookPath),
		}
		res.Results = append(res.Results, hr)
	}
	return res, nil
}

// Uninstall removes BakGuard's rule, skill, and (when present unless SkipHook is true)
// BakGuard's hook entry while leaving all sibling hooks and configs intact.
func Uninstall(opts InstallOptions) (*InstallResult, error) {
	specs, err := resolveHarnesses(opts.Harness, opts.HomeDir, "antigravity")
	if err != nil {
		return nil, err
	}

	res := &InstallResult{
		DryRun:  opts.DryRun,
		Results: make([]HarnessResult, 0, len(specs)),
	}
	for _, sp := range specs {
		hr := HarnessResult{
			Harness:   sp.name,
			RulePath:  sp.rulePath,
			SkillPath: sp.skillPath,
			HookPath:  sp.hookPath,
			DryRun:    opts.DryRun,
		}

		if fileExists(sp.rulePath) {
			if !opts.DryRun {
				if err := os.Remove(sp.rulePath); err != nil && !errors.Is(err, os.ErrNotExist) {
					return nil, fmt.Errorf("uninstall %s rule %q: %w", sp.name, sp.rulePath, err)
				}
			}
			hr.RemovedFiles = append(hr.RemovedFiles, sp.rulePath)
		}

		if fileExists(sp.skillPath) {
			if !opts.DryRun {
				if err := os.Remove(sp.skillPath); err != nil && !errors.Is(err, os.ErrNotExist) {
					return nil, fmt.Errorf("uninstall %s skill %q: %w", sp.name, sp.skillPath, err)
				}
				_ = os.Remove(filepath.Dir(sp.skillPath))
			}
			hr.RemovedFiles = append(hr.RemovedFiles, sp.skillPath)
		}

		if sp.hookPath != "" && !opts.SkipHook && isHookInstalled(sp.name, sp.hookPath) {
			if !opts.DryRun {
				if opts.BackupFn != nil {
					if err := opts.BackupFn(sp.hookPath); err != nil {
						return nil, fmt.Errorf("backup hook config %q: %w", sp.hookPath, err)
					}
					hr.BackedUpFiles = append(hr.BackedUpFiles, sp.hookPath)
				}
				changed, err := uninstallHookConfig(sp.name, sp.hookPath)
				if err != nil {
					return nil, fmt.Errorf("uninstall %s hook %q: %w", sp.name, sp.hookPath, err)
				}
				if changed {
					hr.UpdatedFiles = append(hr.UpdatedFiles, sp.hookPath)
				}
			} else {
				hr.UpdatedFiles = append(hr.UpdatedFiles, sp.hookPath)
			}
		}

		if !opts.DryRun {
			hr.RuleInstalled = fileExists(sp.rulePath)
			hr.SkillInstalled = fileExists(sp.skillPath)
			hr.HookInstalled = isHookInstalled(sp.name, sp.hookPath)
		} else {
			hr.RuleInstalled = false
			hr.SkillInstalled = false
			hr.HookInstalled = opts.SkipHook && isHookInstalled(sp.name, sp.hookPath)
		}

		res.Results = append(res.Results, hr)
	}
	return res, nil
}

func resolveHarnesses(rawHarness, rawHome, defaultHarness string) ([]harnessSpec, error) {
	home := strings.TrimSpace(rawHome)
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("resolve home directory: %w", err)
		}
	}

	h := strings.ToLower(strings.TrimSpace(rawHarness))
	if h == "" {
		h = defaultHarness
	}

	var names []string
	if h == "all" {
		names = append(names, allHarnesses...)
	} else {
		names = []string{h}
	}

	specs := make([]harnessSpec, 0, len(names))
	for _, name := range names {
		switch name {
		case "antigravity":
			specs = append(specs, harnessSpec{
				name:        "antigravity",
				rulePath:    filepath.Join(home, ".gemini", "config", "rules", RuleFileName),
				ruleContent: RuleMarkdown,
				skillPath:   filepath.Join(home, ".agents", "skills", SkillDirName, SkillFileName),
				hookPath:    filepath.Join(home, ".gemini", "config", "hooks.json"),
			})
		case "claude":
			specs = append(specs, harnessSpec{
				name:        "claude",
				rulePath:    filepath.Join(home, ".claude", "rules", RuleFileName),
				ruleContent: RuleMarkdown,
				skillPath:   filepath.Join(home, ".claude", "skills", SkillDirName, SkillFileName),
				hookPath:    filepath.Join(home, ".claude", "settings.json"),
			})
		case "codex":
			specs = append(specs, harnessSpec{
				name:        "codex",
				rulePath:    filepath.Join(home, ".codex", "rules", RuleFileName),
				ruleContent: RuleMarkdown,
				skillPath:   filepath.Join(home, ".agents", "skills", SkillDirName, SkillFileName),
			})
		case "cursor":
			specs = append(specs, harnessSpec{
				name:        "cursor",
				rulePath:    filepath.Join(home, ".cursor", "rules", CursorRuleFileName),
				ruleContent: CursorRuleMarkdown(),
				skillPath:   filepath.Join(home, ".agents", "skills", SkillDirName, SkillFileName),
			})
		case "opencode":
			specs = append(specs, harnessSpec{
				name:        "opencode",
				rulePath:    filepath.Join(home, ".config", "opencode", "rules", RuleFileName),
				ruleContent: RuleMarkdown,
				skillPath:   filepath.Join(home, ".agents", "skills", SkillDirName, SkillFileName),
			})
		default:
			return nil, fmt.Errorf("unsupported harness %q (expected antigravity, claude, codex, cursor, opencode, or all)", name)
		}
	}
	return specs, nil
}

func resolveBakguardBin(explicit string) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		return trimmed
	}
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		return exe
	}
	return "bakguard"
}

func quoteCommandBin(bin string) string {
	if strings.ContainsAny(bin, " \t\"'") {
		return `"` + strings.ReplaceAll(bin, `"`, `\"`) + `"`
	}
	return bin
}

type hookCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
}

type hookMatcherGroup struct {
	Matcher string        `json:"matcher"`
	Hooks   []hookCommand `json:"hooks"`
}

type agyHookConfig struct {
	PreToolUse []hookMatcherGroup `json:"PreToolUse"`
}

func installHookConfig(harness, hookPath, bin string) error {
	switch harness {
	case "antigravity":
		return installAntigravityHook(hookPath, bin)
	case "claude":
		return installClaudeHook(hookPath, bin)
	default:
		return nil
	}
}

func installAntigravityHook(hookPath, bin string) error {
	root, err := readJSONObjectOrEmpty(hookPath)
	if err != nil {
		return err
	}

	entry := agyHookConfig{
		PreToolUse: []hookMatcherGroup{
			{
				Matcher: "write_file|edit_file|run_command|mcp_agy-fast_fast_apply_edits",
				Hooks: []hookCommand{
					{
						Type:    "command",
						Command: quoteCommandBin(bin) + " hook pre-tool --harness antigravity",
						Timeout: 5,
					},
				},
			},
		},
	}
	entryBytes, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	root[antigravityHookKey] = json.RawMessage(entryBytes)
	return writeJSONObjectAtomic(hookPath, root)
}

func installClaudeHook(hookPath, bin string) error {
	root, err := readJSONObjectOrEmpty(hookPath)
	if err != nil {
		return err
	}

	hooksMap := make(map[string]json.RawMessage)
	if rawHooks, ok := root["hooks"]; ok && len(bytes.TrimSpace(rawHooks)) > 0 && !bytes.Equal(bytes.TrimSpace(rawHooks), []byte("null")) {
		if err := json.Unmarshal(rawHooks, &hooksMap); err != nil {
			return fmt.Errorf("parse existing hooks object: %w", err)
		}
	}

	var preTool []json.RawMessage
	if rawPre, ok := hooksMap["PreToolUse"]; ok && len(bytes.TrimSpace(rawPre)) > 0 && !bytes.Equal(bytes.TrimSpace(rawPre), []byte("null")) {
		if err := json.Unmarshal(rawPre, &preTool); err != nil {
			return fmt.Errorf("parse existing PreToolUse array: %w", err)
		}
	}

	filtered := make([]json.RawMessage, 0, len(preTool)+1)
	for _, item := range preTool {
		if isBakguardClaudeEntry(item) {
			continue
		}
		filtered = append(filtered, item)
	}

	entry := hookMatcherGroup{
		Matcher: "Write|Edit|Bash",
		Hooks: []hookCommand{
			{
				Type:    "command",
				Command: quoteCommandBin(bin) + " hook pre-tool --harness claude",
				Timeout: 5,
			},
		},
	}
	entryBytes, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	filtered = append(filtered, json.RawMessage(entryBytes))

	preBytes, err := json.Marshal(filtered)
	if err != nil {
		return err
	}
	hooksMap["PreToolUse"] = json.RawMessage(preBytes)

	hooksBytes, err := json.Marshal(hooksMap)
	if err != nil {
		return err
	}
	root["hooks"] = json.RawMessage(hooksBytes)
	return writeJSONObjectAtomic(hookPath, root)
}

func uninstallHookConfig(harness, hookPath string) (bool, error) {
	if !fileExists(hookPath) {
		return false, nil
	}
	switch harness {
	case "antigravity":
		root, err := readJSONObjectOrEmpty(hookPath)
		if err != nil {
			return false, err
		}
		if _, ok := root[antigravityHookKey]; !ok {
			return false, nil
		}
		delete(root, antigravityHookKey)
		if err := writeJSONObjectAtomic(hookPath, root); err != nil {
			return false, err
		}
		return true, nil

	case "claude":
		root, err := readJSONObjectOrEmpty(hookPath)
		if err != nil {
			return false, err
		}
		rawHooks, ok := root["hooks"]
		if !ok || len(bytes.TrimSpace(rawHooks)) == 0 {
			return false, nil
		}
		var hooksMap map[string]json.RawMessage
		if err := json.Unmarshal(rawHooks, &hooksMap); err != nil {
			return false, fmt.Errorf("parse hooks object: %w", err)
		}
		rawPre, ok := hooksMap["PreToolUse"]
		if !ok || len(bytes.TrimSpace(rawPre)) == 0 {
			return false, nil
		}
		var preTool []json.RawMessage
		if err := json.Unmarshal(rawPre, &preTool); err != nil {
			return false, fmt.Errorf("parse PreToolUse array: %w", err)
		}

		filtered := make([]json.RawMessage, 0, len(preTool))
		removed := false
		for _, item := range preTool {
			if isBakguardClaudeEntry(item) {
				removed = true
				continue
			}
			filtered = append(filtered, item)
		}
		if !removed {
			return false, nil
		}
		if len(filtered) == 0 {
			delete(hooksMap, "PreToolUse")
		} else {
			preBytes, err := json.Marshal(filtered)
			if err != nil {
				return false, err
			}
			hooksMap["PreToolUse"] = json.RawMessage(preBytes)
		}
		if len(hooksMap) == 0 {
			delete(root, "hooks")
		} else {
			hooksBytes, err := json.Marshal(hooksMap)
			if err != nil {
				return false, err
			}
			root["hooks"] = json.RawMessage(hooksBytes)
		}
		if err := writeJSONObjectAtomic(hookPath, root); err != nil {
			return false, err
		}
		return true, nil
	default:
		return false, nil
	}
}

func isHookInstalled(harness, hookPath string) bool {
	if hookPath == "" || !fileExists(hookPath) {
		return false
	}
	root, err := readJSONObjectOrEmpty(hookPath)
	if err != nil {
		return false
	}
	switch harness {
	case "antigravity":
		_, ok := root[antigravityHookKey]
		return ok
	case "claude":
		rawHooks, ok := root["hooks"]
		if !ok {
			return false
		}
		var hooksMap map[string]json.RawMessage
		if err := json.Unmarshal(rawHooks, &hooksMap); err != nil {
			return false
		}
		rawPre, ok := hooksMap["PreToolUse"]
		if !ok {
			return false
		}
		var preTool []json.RawMessage
		if err := json.Unmarshal(rawPre, &preTool); err != nil {
			return false
		}
		for _, item := range preTool {
			if isBakguardClaudeEntry(item) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func isBakguardClaudeEntry(raw json.RawMessage) bool {
	var g hookMatcherGroup
	if err := json.Unmarshal(raw, &g); err != nil {
		return false
	}
	for _, h := range g.Hooks {
		if strings.Contains(h.Command, "hook pre-tool") && strings.Contains(h.Command, "bakguard") {
			return true
		}
	}
	return false
}

func readJSONObjectOrEmpty(path string) (map[string]json.RawMessage, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return make(map[string]json.RawMessage), nil
		}
		return nil, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return make(map[string]json.RawMessage), nil
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &root); err != nil {
		return nil, fmt.Errorf("parse JSON %q: %w", path, err)
	}
	if root == nil {
		root = make(map[string]json.RawMessage)
	}
	return root, nil
}

func writeJSONObjectAtomic(path string, obj map[string]json.RawMessage) error {
	data, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(path, data, 0o644)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-bakguard-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
