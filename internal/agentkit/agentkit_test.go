package agentkit_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/bakguard/internal/agentkit"
)

func TestEmbeddedRuleUnder50Lines(t *testing.T) {
	rule := strings.TrimSpace(agentkit.RuleMarkdown)
	if rule == "" {
		t.Fatal("RuleMarkdown is empty")
	}
	lines := strings.Split(strings.TrimSuffix(agentkit.RuleMarkdown, "\n"), "\n")
	if len(lines) > 50 {
		t.Fatalf("RuleMarkdown has %d lines, want <= 50 lines", len(lines))
	}

	for _, mustContain := range []string{
		"*.bak*",
		"*.orig",
		"*.old",
		"bakguard check",
		"bakguard save",
		"bakguard find",
		"bakguard diff",
		"bakguard restore",
		"--allow-plaintext-sensitive",
	} {
		if !strings.Contains(agentkit.RuleMarkdown, mustContain) {
			t.Errorf("RuleMarkdown missing expected guidance %q", mustContain)
		}
	}

	skill := agentkit.SkillMarkdown
	if !strings.HasPrefix(skill, "---\n") {
		t.Fatal("SkillMarkdown missing YAML frontmatter")
	}
	for _, mustContain := range []string{
		"name: bakguard",
		"description:",
		"SKIP",
		"ALREADY_BACKED_UP",
		"OPTIONAL_EPHEMERAL",
		"BACKUP_RECOMMENDED",
		"BACKUP_REQUIRED",
		"ADOPT_RECOMMENDED",
		"10",
		"11",
		"20",
		"--json",
		"ephemeral",
		"working",
		"milestone",
		"archive",
		"bakguard check",
		"bakguard save",
		"bakguard find",
		"bakguard show",
		"bakguard diff",
		"bakguard restore",
		"bakguard scan",
		"bakguard adopt",
	} {
		if !strings.Contains(skill, mustContain) {
			t.Errorf("SkillMarkdown missing expected section/recipe %q", mustContain)
		}
	}
}

func TestPreToolHookAntigravityAndClaude(t *testing.T) {
	agyCases := []struct {
		name         string
		payload      string
		wantDecision string
		wantReason   string
	}{
		{
			name:         "deny write_file legacy bak",
			payload:      `{"toolCall":{"id":"1","name":"write_file","args":{"Path":"/tmp/Flower_SS_merged.yaml.bak.20261216","Content":"x"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny edit_file legacy backup",
			payload:      `{"toolCall":{"id":"2","name":"edit_file","args":{"Path":"/tmp/hooks.json.backup"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny write_to_file legacy old",
			payload:      `{"toolCall":{"id":"3","name":"write_to_file","args":{"TargetFile":"/tmp/app.conf.old"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny replace_file_content before-date",
			payload:      `{"toolCall":{"id":"4","name":"replace_file_content","args":{"TargetFile":"/tmp/.agentrouter-headers-before-20261110.json"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny mcp_agy-fast_fast_apply_edits orig",
			payload:      `{"toolCall":{"id":"5","name":"mcp_agy-fast_fast_apply_edits","args":{"edits":[{"path":"/tmp/main.go"},{"path":"/tmp/a.orig"}]}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny run_command cp bak",
			payload:      `{"toolCall":{"id":"6","name":"run_command","args":{"CommandLine":"cp config.yaml config.yaml.bak"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny run_command mv old",
			payload:      `{"toolCall":{"id":"7","name":"run_command","args":{"CommandLine":"mv -f app.yaml app.yaml.old"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny run_command redirect bak",
			payload:      `{"toolCall":{"id":"8","name":"run_command","args":{"CommandLine":"cat config.yaml > config.yaml.bak.20261216"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny run_command tee orig",
			payload:      `{"toolCall":{"id":"9","name":"run_command","args":{"CommandLine":"echo test | tee notes.orig"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "allow normal write_file",
			payload:      `{"toolCall":{"id":"10","name":"write_file","args":{"Path":"/tmp/config.yaml","Content":"ok"}}}`,
			wantDecision: "allow",
		},
		{
			name:         "allow normal mcp_agy-fast_fast_apply_edits",
			payload:      `{"toolCall":{"id":"11","name":"mcp_agy-fast_fast_apply_edits","args":{"edits":[{"path":"/tmp/main.go"}]}}}`,
			wantDecision: "allow",
		},
		{
			name:         "allow bakguard adopt command on bak file",
			payload:      `{"toolCall":{"id":"12","name":"run_command","args":{"CommandLine":"bakguard adopt config.yaml.bak --prune-source"}}}`,
			wantDecision: "allow",
		},
		{
			name:         "allow bakguard check command",
			payload:      `{"toolCall":{"id":"13","name":"run_command","args":{"CommandLine":"bakguard check config.yaml.bak.20261216 --json"}}}`,
			wantDecision: "allow",
		},
		{
			name:         "allow normal shell test command",
			payload:      `{"toolCall":{"id":"14","name":"run_command","args":{"CommandLine":"go test -race ./..."}}}`,
			wantDecision: "allow",
		},
		{
			name:         "allow quoted string mentioning .bak",
			payload:      `{"toolCall":{"id":"15","name":"run_command","args":{"CommandLine":"echo 'avoid *.bak files'"}}}`,
			wantDecision: "allow",
		},
		{
			name:         "deny chained bakguard then cp bak",
			payload:      `{"toolCall":{"id":"16","name":"run_command","args":{"CommandLine":"bakguard check config.yaml && cp config.yaml config.yaml.bak"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny sh -c cp bak",
			payload:      `{"toolCall":{"id":"17","name":"run_command","args":{"CommandLine":"sh -c 'cp config.yaml config.yaml.bak'"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny single-quoted redirect target",
			payload:      `{"toolCall":{"id":"18","name":"run_command","args":{"CommandLine":"cat config.yaml >'config.yaml.bak'"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny double-quoted redirect target",
			payload:      `{"toolCall":{"id":"19","name":"run_command","args":{"CommandLine":"echo x >\"config.yaml.bak\""}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny unspaced redirect target",
			payload:      `{"toolCall":{"id":"20","name":"run_command","args":{"CommandLine":"cat config.yaml>config.yaml.bak"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny fd and ampersand redirects",
			payload:      `{"toolCall":{"id":"21","name":"run_command","args":{"CommandLine":"cat config.yaml 1>'a.orig' && cmd &>\"b.old\""}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny single ampersand background separator",
			payload:      `{"toolCall":{"id":"22","name":"run_command","args":{"CommandLine":"echo ok & cp a a.bak"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "allow 2>&1 with normal command",
			payload:      `{"toolCall":{"id":"23","name":"run_command","args":{"CommandLine":"go test ./... 2>&1"}}}`,
			wantDecision: "allow",
		},
		{
			name:         "deny subshell paren grouping",
			payload:      `{"toolCall":{"id":"24","name":"run_command","args":{"CommandLine":"(cp a a.bak)"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny brace grouping",
			payload:      `{"toolCall":{"id":"25","name":"run_command","args":{"CommandLine":"{ cp a a.bak; }"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny sudo with -u flag",
			payload:      `{"toolCall":{"id":"26","name":"run_command","args":{"CommandLine":"sudo -u root cp a a.bak"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny env with -i and env assignment",
			payload:      `{"toolCall":{"id":"27","name":"run_command","args":{"CommandLine":"env -i FOO=bar cp a a.bak"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "deny env -u VAR cp bak",
			payload:      `{"toolCall":{"id":"28","name":"run_command","args":{"CommandLine":"env -u HOME cp a a.bak"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "allow cp -t dir with legacy source filename",
			payload:      `{"toolCall":{"id":"29","name":"run_command","args":{"CommandLine":"cp -t /tmp a.txt b.bak"}}}`,
			wantDecision: "allow",
		},
		{
			name:         "deny cp -t targeting legacy dir name",
			payload:      `{"toolCall":{"id":"30","name":"run_command","args":{"CommandLine":"cp -t /tmp/dir.bak a.txt"}}}`,
			wantDecision: "deny",
			wantReason:   "bakguard",
		},
		{
			name:         "allow cp --target-directory dir with legacy source filename",
			payload:      `{"toolCall":{"id":"31","name":"run_command","args":{"CommandLine":"cp --target-directory /tmp a.txt b.bak"}}}`,
			wantDecision: "allow",
		},
	}

	for _, tc := range agyCases {
		t.Run("antigravity/"+tc.name, func(t *testing.T) {
			out, err := agentkit.EvalPreTool("antigravity", strings.NewReader(tc.payload))
			if err != nil {
				t.Fatalf("EvalPreTool error: %v", err)
			}

			var raw map[string]any
			if err := json.Unmarshal(out, &raw); err != nil {
				t.Fatalf("unmarshal output %q: %v", string(out), err)
			}
			for k := range raw {
				if k != "decision" && k != "reason" {
					t.Fatalf("unexpected top-level key %q in Antigravity output: %s", k, string(out))
				}
			}
			if raw["decision"] != tc.wantDecision {
				t.Fatalf("decision = %v, want %q (output=%s)", raw["decision"], tc.wantDecision, string(out))
			}
			if tc.wantReason != "" {
				reason, _ := raw["reason"].(string)
				if !strings.Contains(strings.ToLower(reason), tc.wantReason) {
					t.Fatalf("reason = %q, want substring %q", reason, tc.wantReason)
				}
			}
		})
	}

	// Claude Code PreToolUse tests.
	claudeDenyPayload := `{"tool_name":"Write","tool_input":{"file_path":"/tmp/foo.yaml.bak.20261216"}}`
	out, err := agentkit.EvalPreTool("claude", strings.NewReader(claudeDenyPayload))
	if err != nil {
		t.Fatalf("EvalPreTool claude write error: %v", err)
	}
	var claudeDeny struct {
		HookSpecificOutput struct {
			HookEventName            string `json:"hookEventName"`
			PermissionDecision       string `json:"permissionDecision"`
			PermissionDecisionReason string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out, &claudeDeny); err != nil {
		t.Fatalf("unmarshal claude deny: %v", err)
	}
	if claudeDeny.HookSpecificOutput.HookEventName != "PreToolUse" ||
		claudeDeny.HookSpecificOutput.PermissionDecision != "deny" ||
		claudeDeny.HookSpecificOutput.PermissionDecisionReason == "" {
		t.Fatalf("unexpected claude deny payload: %s", string(out))
	}

	claudeBashDeny := `{"tool_name":"Bash","tool_input":{"command":"cp a.conf a.conf.orig"}}`
	out, err = agentkit.EvalPreTool("claude", strings.NewReader(claudeBashDeny))
	if err != nil {
		t.Fatalf("EvalPreTool claude bash error: %v", err)
	}
	if !strings.Contains(string(out), `"permissionDecision":"deny"`) {
		t.Fatalf("expected claude bash deny, got: %s", string(out))
	}

	claudeAllow := `{"tool_name":"Edit","tool_input":{"file_path":"/tmp/app.yaml"}}`
	out, err = agentkit.EvalPreTool("claude", strings.NewReader(claudeAllow))
	if err != nil {
		t.Fatalf("EvalPreTool claude allow error: %v", err)
	}
	if string(bytes.TrimSpace(out)) != "{}" {
		t.Fatalf("claude allow = %s, want {}", string(out))
	}
}

func TestInstallerSafeHookMergeAndUninstall(t *testing.T) {
	home := t.TempDir()

	// Pre-populate Antigravity hooks.json with an existing sibling hook.
	agyHookPath := filepath.Join(home, ".gemini", "config", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(agyHookPath), 0o755); err != nil {
		t.Fatalf("mkdir hooks dir: %v", err)
	}
	siblingHooks := `{
  "paseo-agy-auto-compact": {
    "PreInvocation": [
      {
        "type": "command",
        "command": "/usr/local/bin/node brake.mjs",
        "timeout": 5
      }
    ]
  }
}
`
	if err := os.WriteFile(agyHookPath, []byte(siblingHooks), 0o644); err != nil {
		t.Fatalf("write sibling hooks.json: %v", err)
	}

	// 1. Default install (WithHook=false) writes Rule + Skill WITHOUT touching hooks.json.
	res, err := agentkit.Install(agentkit.InstallOptions{
		Harness: "antigravity",
		HomeDir: home,
	})
	if err != nil {
		t.Fatalf("default Install error: %v", err)
	}
	if len(res.Results) != 1 || !res.Results[0].RuleInstalled || !res.Results[0].SkillInstalled || res.Results[0].HookInstalled {
		t.Fatalf("unexpected default install result: %+v", res)
	}
	gotHooksRaw, err := os.ReadFile(agyHookPath)
	if err != nil {
		t.Fatalf("read hooks.json: %v", err)
	}
	if string(gotHooksRaw) != siblingHooks {
		t.Fatalf("default install modified hooks.json:\ngot:\n%s\nwant:\n%s", string(gotHooksRaw), siblingHooks)
	}

	// 2. Opt-in --with-hook calls BackupFn before modifying hooks.json and merges only "bakguard-guardrail".
	var backedUp []string
	res, err = agentkit.Install(agentkit.InstallOptions{
		Harness:     "antigravity",
		WithHook:    true,
		HomeDir:     home,
		BakguardBin: "/usr/local/bin/bakguard",
		BackupFn: func(path string) error {
			backedUp = append(backedUp, path)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Install WithHook error: %v", err)
	}
	if len(backedUp) != 1 || backedUp[0] != agyHookPath {
		t.Fatalf("BackupFn calls = %v, want [%s]", backedUp, agyHookPath)
	}
	if !res.Results[0].HookInstalled {
		t.Fatalf("expected HookInstalled=true, got %+v", res.Results[0])
	}

	var merged map[string]json.RawMessage
	if err := json.Unmarshal(mustReadFile(t, agyHookPath), &merged); err != nil {
		t.Fatalf("unmarshal merged hooks.json: %v", err)
	}
	if _, ok := merged["paseo-agy-auto-compact"]; !ok {
		t.Fatal("sibling paseo-agy-auto-compact was lost on hook merge")
	}
	guardRaw, ok := merged["bakguard-guardrail"]
	if !ok {
		t.Fatal("bakguard-guardrail key missing after --with-hook")
	}
	var guardCfg struct {
		PreToolUse []struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
			} `json:"hooks"`
		} `json:"PreToolUse"`
	}
	if err := json.Unmarshal(guardRaw, &guardCfg); err != nil {
		t.Fatalf("unmarshal bakguard-guardrail: %v", err)
	}
	if len(guardCfg.PreToolUse) != 1 ||
		guardCfg.PreToolUse[0].Matcher != "write_file|edit_file|run_command|mcp_agy-fast_fast_apply_edits" ||
		len(guardCfg.PreToolUse[0].Hooks) != 1 ||
		guardCfg.PreToolUse[0].Hooks[0].Command != "/usr/local/bin/bakguard hook pre-tool --harness antigravity" ||
		guardCfg.PreToolUse[0].Hooks[0].Timeout != 5 {
		t.Fatalf("unexpected bakguard-guardrail schema: %s", string(guardRaw))
	}

	// Verify Status reports installed.
	st, err := agentkit.Status(agentkit.StatusOptions{Harness: "antigravity", HomeDir: home})
	if err != nil {
		t.Fatalf("Status error: %v", err)
	}
	if !st.Results[0].RuleInstalled || !st.Results[0].SkillInstalled || !st.Results[0].HookInstalled {
		t.Fatalf("unexpected Status: %+v", st.Results[0])
	}

	// 3. Uninstall removes ONLY BakGuard's rule, skill, and "bakguard-guardrail", keeping sibling intact.
	unRes, err := agentkit.Uninstall(agentkit.InstallOptions{
		Harness: "antigravity",
		HomeDir: home,
	})
	if err != nil {
		t.Fatalf("Uninstall error: %v", err)
	}
	if unRes.Results[0].RuleInstalled || unRes.Results[0].SkillInstalled || unRes.Results[0].HookInstalled {
		t.Fatalf("expected all uninstalled, got: %+v", unRes.Results[0])
	}

	var afterUninstall map[string]json.RawMessage
	if err := json.Unmarshal(mustReadFile(t, agyHookPath), &afterUninstall); err != nil {
		t.Fatalf("unmarshal after uninstall: %v", err)
	}
	if _, ok := afterUninstall["bakguard-guardrail"]; ok {
		t.Fatal("bakguard-guardrail still present after Uninstall")
	}
	if _, ok := afterUninstall["paseo-agy-auto-compact"]; !ok {
		t.Fatal("sibling paseo-agy-auto-compact removed during Uninstall")
	}

	// 4. Test Claude Code settings.json merge/uninstall and all-harness install.
	claudeSettings := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(claudeSettings), 0o755); err != nil {
		t.Fatal(err)
	}
	existingClaude := `{"model":"sonnet","hooks":{"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"echo read"}]}]}}`
	if err := os.WriteFile(claudeSettings, []byte(existingClaude), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := agentkit.Install(agentkit.InstallOptions{
		Harness:     "all",
		WithHook:    true,
		HomeDir:     home,
		BakguardBin: "bakguard",
	}); err != nil {
		t.Fatalf("Install all WithHook error: %v", err)
	}

	// Verify cursor .mdc, codex, opencode, claude files exist.
	for _, p := range []string{
		filepath.Join(home, ".claude", "rules", "bakguard-backup-discipline.md"),
		filepath.Join(home, ".claude", "skills", "bakguard", "SKILL.md"),
		filepath.Join(home, ".codex", "rules", "bakguard-backup-discipline.md"),
		filepath.Join(home, ".cursor", "rules", "bakguard-backup-discipline.mdc"),
		filepath.Join(home, ".config", "opencode", "rules", "bakguard-backup-discipline.md"),
		filepath.Join(home, ".agents", "skills", "bakguard", "SKILL.md"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("expected installed file %q: %v", p, err)
		}
	}

	if _, err := agentkit.Uninstall(agentkit.InstallOptions{Harness: "claude", HomeDir: home}); err != nil {
		t.Fatalf("Uninstall claude error: %v", err)
	}
	claudeAfter := string(mustReadFile(t, claudeSettings))
	if !strings.Contains(claudeAfter, `"echo read"`) || !strings.Contains(claudeAfter, `"sonnet"`) {
		t.Fatalf("Uninstall claude removed existing settings/hooks: %s", claudeAfter)
	}
	if strings.Contains(claudeAfter, "bakguard") {
		t.Fatalf("Uninstall claude left bakguard hook entry: %s", claudeAfter)
	}
}

func TestCCSwitchHarnessesAndGranularSetComponent(t *testing.T) {
	home := t.TempDir()

	// Create only a subset of harness directories to verify Detected detection.
	for _, rel := range []string{".claude", ".gemini", ".openclaw", ".kimi"} {
		if err := os.MkdirAll(filepath.Join(home, rel), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	st, err := agentkit.Status(agentkit.StatusOptions{Harness: "all", HomeDir: home})
	if err != nil {
		t.Fatalf("Status all: %v", err)
	}
	if len(st.Results) != 13 {
		t.Fatalf("expected 13 supported harnesses (CC Switch + OMP), got %d", len(st.Results))
	}
	detectedCount := 0
	for _, r := range st.Results {
		if r.DisplayName == "" {
			t.Errorf("harness %q missing DisplayName", r.Harness)
		}
		if r.Detected {
			detectedCount++
		}
	}
	if detectedCount != 4 {
		t.Fatalf("expected 4 detected harnesses, got %d", detectedCount)
	}

	// Batch install only detected harnesses.
	inst, err := agentkit.Install(agentkit.InstallOptions{
		Harness: "detected",
		HomeDir: home,
	})
	if err != nil {
		t.Fatalf("Install detected: %v", err)
	}
	if len(inst.Results) != 4 {
		t.Fatalf("expected 4 installed detected harnesses, got %d", len(inst.Results))
	}

	// Granular toggle: disable rule on openclaw, verify skill stays intact.
	hr, err := agentkit.SetComponent(agentkit.SetComponentOptions{
		Harness:   "openclaw",
		Component: "rule",
		Enable:    false,
		HomeDir:   home,
	})
	if err != nil {
		t.Fatalf("SetComponent disable rule: %v", err)
	}
	if hr.RuleInstalled || !hr.SkillInstalled {
		t.Fatalf("expected rule=false skill=true, got %+v", hr)
	}

	// Granular toggle: enable hook on claude, then disable it.
	hr, err = agentkit.SetComponent(agentkit.SetComponentOptions{
		Harness:     "claude",
		Component:   "hook",
		Enable:      true,
		HomeDir:     home,
		BakguardBin: "/usr/local/bin/bakguard",
	})
	if err != nil || !hr.HookInstalled {
		t.Fatalf("SetComponent enable hook: hr=%+v err=%v", hr, err)
	}
	hr, err = agentkit.SetComponent(agentkit.SetComponentOptions{
		Harness:   "claude",
		Component: "hook",
		Enable:    false,
		HomeDir:   home,
	})
	if err != nil || hr.HookInstalled || !hr.RuleInstalled || !hr.SkillInstalled {
		t.Fatalf("SetComponent disable hook: hr=%+v err=%v", hr, err)
	}

	// Uninstall detected harnesses cleanly.
	un, err := agentkit.Uninstall(agentkit.InstallOptions{
		Harness: "detected",
		HomeDir: home,
	})
	if err != nil {
		t.Fatalf("Uninstall detected: %v", err)
	}
	for _, r := range un.Results {
		if r.RuleInstalled || r.SkillInstalled || r.HookInstalled {
			t.Errorf("harness %q still has installed asset after uninstall: %+v", r.Harness, r)
		}
	}
}

func TestOMPHarnessAndHook(t *testing.T) {
	home := t.TempDir()
	ompAgentDir := filepath.Join(home, ".omp", "agent")
	siblingExt := filepath.Join(ompAgentDir, "extensions", "notify.ts")
	if err := os.MkdirAll(filepath.Dir(siblingExt), 0o755); err != nil {
		t.Fatalf("mkdir omp extensions: %v", err)
	}
	if err := os.WriteFile(siblingExt, []byte("export default function notify() {}\n"), 0o644); err != nil {
		t.Fatalf("write sibling ext: %v", err)
	}

	inst, err := agentkit.Install(agentkit.InstallOptions{
		Harness:     "omp",
		WithHook:    true,
		HomeDir:     home,
		BakguardBin: "/usr/local/bin/bakguard",
	})
	if err != nil {
		t.Fatalf("Install omp: %v", err)
	}
	if len(inst.Results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(inst.Results))
	}
	hr := inst.Results[0]
	if !hr.Detected || !hr.SupportsHook || !hr.RuleInstalled || !hr.SkillInstalled || !hr.HookInstalled {
		t.Fatalf("unexpected omp install status: %+v", hr)
	}
	ruleBytes := string(mustReadFile(t, hr.RulePath))
	if !strings.Contains(ruleBytes, "alwaysApply: true") {
		t.Fatalf("expected OMP alwaysApply frontmatter in rule: %s", ruleBytes)
	}
	hookBytes := string(mustReadFile(t, hr.HookPath))
	if !strings.Contains(hookBytes, `"/usr/local/bin/bakguard"`) || !strings.Contains(hookBytes, `pi.on("tool_call"`) {
		t.Fatalf("unexpected OMP hook extension content: %s", hookBytes)
	}

	// EvalPreTool for omp: block write/edit/bash ad-hoc backups, allow normal files.
	ompCases := []struct {
		name      string
		payload   string
		wantBlock bool
	}{
		{
			name:      "block_write_bak",
			payload:   `{"toolName":"write","input":{"path":"/tmp/models.yml.bak_20261217"}}`,
			wantBlock: true,
		},
		{
			name:      "block_edit_orig",
			payload:   `{"toolName":"edit","input":{"path":"/tmp/config.yaml.orig"}}`,
			wantBlock: true,
		},
		{
			name:      "block_bash_cp_bak",
			payload:   `{"toolName":"bash","input":{"command":"cp app.yaml app.yaml.bak"}}`,
			wantBlock: true,
		},
		{
			name:      "allow_normal_write",
			payload:   `{"toolName":"write","input":{"path":"/tmp/models.yml"}}`,
			wantBlock: false,
		},
		{
			name:      "allow_read",
			payload:   `{"toolName":"read","input":{"path":"/tmp/models.yml.bak"}}`,
			wantBlock: false,
		},
	}
	for _, tc := range ompCases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := agentkit.EvalPreTool("omp", strings.NewReader(tc.payload))
			if err != nil {
				t.Fatalf("EvalPreTool(omp): %v", err)
			}
			var parsed struct {
				Block  bool   `json:"block"`
				Reason string `json:"reason"`
			}
			if err := json.Unmarshal(out, &parsed); err != nil {
				t.Fatalf("unmarshal omp decision %q: %v", string(out), err)
			}
			if parsed.Block != tc.wantBlock {
				t.Fatalf("payload=%s block=%v want=%v out=%s", tc.payload, parsed.Block, tc.wantBlock, string(out))
			}
			if tc.wantBlock && parsed.Reason == "" {
				t.Fatalf("expected non-empty reason when blocked")
			}
		})
	}

	// Granular hook toggle off & back on.
	off, err := agentkit.SetComponent(agentkit.SetComponentOptions{
		Harness:   "omp",
		Component: "hook",
		Enable:    false,
		HomeDir:   home,
	})
	if err != nil || off.HookInstalled || !off.RuleInstalled || !off.SkillInstalled {
		t.Fatalf("SetComponent omp hook off: hr=%+v err=%v", off, err)
	}
	on, err := agentkit.SetComponent(agentkit.SetComponentOptions{
		Harness:     "omp",
		Component:   "hook",
		Enable:      true,
		HomeDir:     home,
		BakguardBin: "/usr/local/bin/bakguard",
	})
	if err != nil || !on.HookInstalled {
		t.Fatalf("SetComponent omp hook on: hr=%+v err=%v", on, err)
	}

	// Uninstall cleans up BakGuard files while leaving sibling extensions untouched.
	un, err := agentkit.Uninstall(agentkit.InstallOptions{
		Harness: "omp",
		HomeDir: home,
	})
	if err != nil {
		t.Fatalf("Uninstall omp: %v", err)
	}
	if un.Results[0].RuleInstalled || un.Results[0].SkillInstalled || un.Results[0].HookInstalled {
		t.Fatalf("expected omp fully uninstalled, got %+v", un.Results[0])
	}
	if _, err := os.Stat(siblingExt); err != nil {
		t.Fatalf("sibling OMP extension must remain intact: %v", err)
	}
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %q: %v", path, err)
	}
	return b
}
