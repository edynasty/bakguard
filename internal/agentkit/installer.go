package agentkit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const antigravityHookKey = "bakguard-guardrail"

// allHarnesses lists all supported AI coding agent harnesses (matching CC Switch parity).
var allHarnesses = []string{
	"claude",
	"codex",
	"gemini",
	"antigravity",
	"omp",
	"opencode",
	"openclaw",
	"cursor",
	"copilot",
	"codebuddy",
	"qoder",
	"kimi",
	"hermes",
}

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

// SetComponentOptions configures installing or uninstalling a single component
// ("rule", "skill", or "hook") for one harness.
type SetComponentOptions struct {
	Harness     string
	Component   string // "rule", "skill", "hook"
	Enable      bool
	HomeDir     string
	BakguardBin string
	BackupFn    func(path string) error
}

// HarnessResult reports installed paths and actions performed for one agent harness.
type HarnessResult struct {
	Harness        string   `json:"harness"`
	DisplayName    string   `json:"display_name,omitempty"`
	DetectDir      string   `json:"detect_dir,omitempty"`
	Detected       bool     `json:"detected"`
	SupportsHook   bool     `json:"supports_hook"`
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
	displayName string
	detectDir   string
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
			Harness:      sp.name,
			DisplayName:  sp.displayName,
			DetectDir:    sp.detectDir,
			Detected:     dirExists(sp.detectDir),
			SupportsHook: sp.hookPath != "",
			RulePath:     sp.rulePath,
			SkillPath:    sp.skillPath,
			HookPath:     sp.hookPath,
			DryRun:       opts.DryRun,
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
			DisplayName:    sp.displayName,
			DetectDir:      sp.detectDir,
			Detected:       dirExists(sp.detectDir),
			SupportsHook:   sp.hookPath != "",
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

// SetComponent installs or uninstalls a single component ("rule", "skill", or "hook")
// for a specific harness without disturbing other components or sibling configs.
func SetComponent(opts SetComponentOptions) (*HarnessResult, error) {
	specs, err := resolveHarnesses(opts.Harness, opts.HomeDir, "")
	if err != nil {
		return nil, err
	}
	if len(specs) != 1 {
		return nil, fmt.Errorf("SetComponent requires a single harness name, got %q", opts.Harness)
	}
	sp := specs[0]
	comp := strings.ToLower(strings.TrimSpace(opts.Component))
	bin := resolveBakguardBin(opts.BakguardBin)

	hr := HarnessResult{
		Harness:      sp.name,
		DisplayName:  sp.displayName,
		DetectDir:    sp.detectDir,
		Detected:     dirExists(sp.detectDir),
		SupportsHook: sp.hookPath != "",
		RulePath:     sp.rulePath,
		SkillPath:    sp.skillPath,
		HookPath:     sp.hookPath,
	}

	switch comp {
	case "rule":
		if opts.Enable {
			if err := writeFileAtomic(sp.rulePath, []byte(sp.ruleContent), 0o644); err != nil {
				return nil, fmt.Errorf("install %s rule %q: %w", sp.name, sp.rulePath, err)
			}
			hr.UpdatedFiles = append(hr.UpdatedFiles, sp.rulePath)
		} else if fileExists(sp.rulePath) {
			if err := os.Remove(sp.rulePath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("uninstall %s rule %q: %w", sp.name, sp.rulePath, err)
			}
			hr.RemovedFiles = append(hr.RemovedFiles, sp.rulePath)
		}
	case "skill":
		if opts.Enable {
			if err := writeFileAtomic(sp.skillPath, []byte(SkillMarkdown), 0o644); err != nil {
				return nil, fmt.Errorf("install %s skill %q: %w", sp.name, sp.skillPath, err)
			}
			hr.UpdatedFiles = append(hr.UpdatedFiles, sp.skillPath)
		} else if fileExists(sp.skillPath) {
			if err := os.Remove(sp.skillPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("uninstall %s skill %q: %w", sp.name, sp.skillPath, err)
			}
			_ = os.Remove(filepath.Dir(sp.skillPath))
			hr.RemovedFiles = append(hr.RemovedFiles, sp.skillPath)
		}
	case "hook":
		if sp.hookPath == "" {
			return nil, fmt.Errorf("harness %q does not support PreToolUse hooks", sp.name)
		}
		if opts.Enable {
			if fileExists(sp.hookPath) && opts.BackupFn != nil {
				if err := opts.BackupFn(sp.hookPath); err != nil {
					return nil, fmt.Errorf("backup existing hook config %q: %w", sp.hookPath, err)
				}
				hr.BackedUpFiles = append(hr.BackedUpFiles, sp.hookPath)
			}
			if err := installHookConfig(sp.name, sp.hookPath, bin); err != nil {
				return nil, fmt.Errorf("install %s hook %q: %w", sp.name, sp.hookPath, err)
			}
			hr.UpdatedFiles = append(hr.UpdatedFiles, sp.hookPath)
		} else if isHookInstalled(sp.name, sp.hookPath) {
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
		}
	default:
		return nil, fmt.Errorf("unsupported component %q (expected rule, skill, or hook)", opts.Component)
	}

	hr.RuleInstalled = fileExists(sp.rulePath)
	hr.SkillInstalled = fileExists(sp.skillPath)
	hr.HookInstalled = isHookInstalled(sp.name, sp.hookPath)
	return &hr, nil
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
			Harness:      sp.name,
			DisplayName:  sp.displayName,
			DetectDir:    sp.detectDir,
			Detected:     dirExists(sp.detectDir),
			SupportsHook: sp.hookPath != "",
			RulePath:     sp.rulePath,
			SkillPath:    sp.skillPath,
			HookPath:     sp.hookPath,
			DryRun:       opts.DryRun,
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
	switch h {
	case "all":
		names = append(names, allHarnesses...)
	case "detected":
		for _, candidate := range allHarnesses {
			sp, ok := buildHarnessSpec(candidate, home)
			if ok && dirExists(sp.detectDir) {
				names = append(names, candidate)
			}
		}
		if len(names) == 0 {
			names = append(names, "antigravity")
		}
	default:
		names = []string{h}
	}

	specs := make([]harnessSpec, 0, len(names))
	for _, name := range names {
		sp, ok := buildHarnessSpec(name, home)
		if !ok {
			return nil, fmt.Errorf("unsupported harness %q (expected one of %s, detected, or all)", name, strings.Join(allHarnesses, ", "))
		}
		specs = append(specs, sp)
	}
	return specs, nil
}

func buildHarnessSpec(name, home string) (harnessSpec, bool) {
	switch name {
	case "claude":
		return harnessSpec{
			name:        "claude",
			displayName: "Claude Code",
			detectDir:   filepath.Join(home, ".claude"),
			rulePath:    filepath.Join(home, ".claude", "rules", RuleFileName),
			ruleContent: RuleMarkdown,
			skillPath:   filepath.Join(home, ".claude", "skills", SkillDirName, SkillFileName),
			hookPath:    filepath.Join(home, ".claude", "settings.json"),
		}, true
	case "codex":
		return harnessSpec{
			name:        "codex",
			displayName: "Codex",
			detectDir:   filepath.Join(home, ".codex"),
			rulePath:    filepath.Join(home, ".codex", "rules", RuleFileName),
			ruleContent: RuleMarkdown,
			skillPath:   filepath.Join(home, ".codex", "skills", SkillDirName, SkillFileName),
		}, true
	case "gemini":
		return harnessSpec{
			name:        "gemini",
			displayName: "Gemini CLI",
			detectDir:   filepath.Join(home, ".gemini"),
			rulePath:    filepath.Join(home, ".gemini", "rules", RuleFileName),
			ruleContent: RuleMarkdown,
			skillPath:   filepath.Join(home, ".gemini", "skills", SkillDirName, SkillFileName),
		}, true
	case "antigravity":
		return harnessSpec{
			name:        "antigravity",
			displayName: "Antigravity",
			detectDir:   filepath.Join(home, ".gemini", "config"),
			rulePath:    filepath.Join(home, ".gemini", "config", "rules", RuleFileName),
			ruleContent: RuleMarkdown,
			skillPath:   filepath.Join(home, ".agents", "skills", SkillDirName, SkillFileName),
			hookPath:    filepath.Join(home, ".gemini", "config", "hooks.json"),
		}, true
	case "omp":
		return harnessSpec{
			name:        "omp",
			displayName: "Oh My Pi (OMP)",
			detectDir:   filepath.Join(home, ".omp", "agent"),
			rulePath:    filepath.Join(home, ".omp", "agent", "rules", RuleFileName),
			ruleContent: OMPRuleMarkdown(),
			skillPath:   filepath.Join(home, ".omp", "agent", "skills", SkillDirName, SkillFileName),
			hookPath:    filepath.Join(home, ".omp", "agent", "extensions", OMPExtensionFileName),
		}, true
	case "opencode":
		return harnessSpec{
			name:        "opencode",
			displayName: "OpenCode",
			detectDir:   filepath.Join(home, ".config", "opencode"),
			rulePath:    filepath.Join(home, ".config", "opencode", "rules", RuleFileName),
			ruleContent: RuleMarkdown,
			skillPath:   filepath.Join(home, ".config", "opencode", "skills", SkillDirName, SkillFileName),
		}, true
	case "openclaw":
		return harnessSpec{
			name:        "openclaw",
			displayName: "OpenClaw",
			detectDir:   filepath.Join(home, ".openclaw"),
			rulePath:    filepath.Join(home, ".openclaw", "rules", RuleFileName),
			ruleContent: RuleMarkdown,
			skillPath:   filepath.Join(home, ".openclaw", "skills", SkillDirName, SkillFileName),
		}, true
	case "cursor":
		return harnessSpec{
			name:        "cursor",
			displayName: "Cursor",
			detectDir:   filepath.Join(home, ".cursor"),
			rulePath:    filepath.Join(home, ".cursor", "rules", CursorRuleFileName),
			ruleContent: CursorRuleMarkdown(),
			skillPath:   filepath.Join(home, ".cursor", "skills", SkillDirName, SkillFileName),
		}, true
	case "copilot":
		return harnessSpec{
			name:        "copilot",
			displayName: "GitHub Copilot",
			detectDir:   filepath.Join(home, ".copilot"),
			rulePath:    filepath.Join(home, ".copilot", "rules", RuleFileName),
			ruleContent: RuleMarkdown,
			skillPath:   filepath.Join(home, ".copilot", "skills", SkillDirName, SkillFileName),
		}, true
	case "codebuddy":
		return harnessSpec{
			name:        "codebuddy",
			displayName: "CodeBuddy",
			detectDir:   filepath.Join(home, ".codebuddy"),
			rulePath:    filepath.Join(home, ".codebuddy", "rules", RuleFileName),
			ruleContent: RuleMarkdown,
			skillPath:   filepath.Join(home, ".codebuddy", "skills", SkillDirName, SkillFileName),
		}, true
	case "qoder":
		return harnessSpec{
			name:        "qoder",
			displayName: "Qoder",
			detectDir:   filepath.Join(home, ".qoder"),
			rulePath:    filepath.Join(home, ".qoder", "rules", RuleFileName),
			ruleContent: RuleMarkdown,
			skillPath:   filepath.Join(home, ".qoder", "skills", SkillDirName, SkillFileName),
		}, true
	case "kimi":
		return harnessSpec{
			name:        "kimi",
			displayName: "Kimi CLI",
			detectDir:   filepath.Join(home, ".kimi"),
			rulePath:    filepath.Join(home, ".kimi", "rules", RuleFileName),
			ruleContent: RuleMarkdown,
			skillPath:   filepath.Join(home, ".kimi", "skills", SkillDirName, SkillFileName),
		}, true
	case "hermes":
		return harnessSpec{
			name:        "hermes",
			displayName: "Hermes Agent",
			detectDir:   filepath.Join(home, ".hermes"),
			rulePath:    filepath.Join(home, ".hermes", "rules", RuleFileName),
			ruleContent: RuleMarkdown,
			skillPath:   filepath.Join(home, ".hermes", "skills", SkillDirName, SkillFileName),
		}, true
	default:
		return harnessSpec{}, false
	}
}

func resolveBakguardBin(explicit string) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		return trimmed
	}
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		base := strings.ToLower(filepath.Base(exe))
		if !strings.Contains(exe, ".app/Contents/MacOS/") && base == "bakguard" {
			return exe
		}
	}
	if p, err := exec.LookPath("bakguard"); err == nil && p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	candidates := []string{
		"/opt/homebrew/bin/bakguard",
		"/usr/local/bin/bakguard",
	}
	if home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".local", "bin", "bakguard"),
			filepath.Join(home, "go", "bin", "bakguard"),
		)
	}
	for _, c := range candidates {
		if fileExists(c) {
			return c
		}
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
	case "omp":
		return installOMPHook(hookPath, bin)
	default:
		return nil
	}
}

func installOMPHook(hookPath, bin string) error {
	binJSON, err := json.Marshal(bin)
	if err != nil {
		return err
	}
	script := fmt.Sprintf(`// Managed by BakGuard — PreToolUse guardrail extension for Oh My Pi (OMP).
// Evaluates write/edit/patch/bash tool calls via bakguard hook pre-tool --harness omp.
import { spawnSync } from "node:child_process";

const BAKGUARD_BIN = %s;
const GUARDED_TOOLS = new Set(["write", "edit", "multi_edit", "patch", "bash"]);

export default function bakguardGuardrail(pi: any): void {
  pi.on("tool_call", (event: any) => {
    try {
      const toolName = String(event?.toolName ?? "").trim();
      if (!GUARDED_TOOLS.has(toolName)) return;
      const payload = JSON.stringify({
        toolName,
        input: event?.input ?? {},
      });
      const res = spawnSync(BAKGUARD_BIN, ["hook", "pre-tool", "--harness", "omp"], {
        input: payload,
        encoding: "utf8",
        timeout: 5000,
      });
      if (res.status !== 0 || !res.stdout) return;
      const out = JSON.parse(res.stdout.trim());
      if (out && out.block === true && typeof out.reason === "string" && out.reason.length > 0) {
        return { block: true, reason: out.reason };
      }
    } catch {
      // Fail open so BakGuard never breaks normal OMP editing.
    }
    return undefined;
  });
}
`, string(binJSON))
	return writeFileAtomic(hookPath, []byte(script), 0o644)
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
	case "omp":
		if err := os.Remove(hookPath); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false, nil
			}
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
	if harness == "omp" {
		return true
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

func dirExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
