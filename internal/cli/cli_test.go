package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/bakguard/internal/cli"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/local"
)

func runCLI(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	code := cli.ExecuteArgs(args, strings.NewReader(stdin), &outBuf, &errBuf)
	return code, outBuf.String(), errBuf.String()
}

func mustUnmarshalJSON(t *testing.T, raw string, dst any) {
	t.Helper()
	if err := json.Unmarshal([]byte(raw), dst); err != nil {
		t.Fatalf("invalid JSON:\n%s\nerr: %v", raw, err)
	}
}

func TestCLIEndToEndWorkflowJSON(t *testing.T) {
	tmpRoot := t.TempDir()
	home := filepath.Join(tmpRoot, "home")
	cfgFile := filepath.Join(tmpRoot, "config", "config.yaml")
	dataDir := filepath.Join(tmpRoot, "data")
	remoteDir := filepath.Join(tmpRoot, "remote-nas")
	workDir := filepath.Join(tmpRoot, "work")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("BAKGUARD_CONFIG", cfgFile)
	t.Setenv("BAKGUARD_DATA_DIR", dataDir)
	t.Setenv("BAKGUARD_AGENT_MODE", "")
	t.Setenv("BAKGUARD_ACTOR", "")

	// 1. init
	code, out, errOut := runCLI(t, "", "init", "--json")
	if code != 0 {
		t.Fatalf("init exit=%d out=%s err=%s", code, out, errOut)
	}
	var initRes struct {
		ConfigFile string `json:"config_file"`
		HostID     string `json:"host_id"`
	}
	mustUnmarshalJSON(t, out, &initRes)
	if initRes.ConfigFile != cfgFile || initRes.HostID == "" {
		t.Fatalf("unexpected init result: %+v", initRes)
	}

	// 2. check(10 BACKUP_REQUIRED) on non-git file
	targetFile := filepath.Join(workDir, "nginx.conf")
	originalContent := []byte("server { listen 80; }\n")
	if err := os.WriteFile(targetFile, originalContent, 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, "", "check", targetFile, "--json")
	if code != cli.ExitBackupNeeded {
		t.Fatalf("check exit=%d, want %d (out=%s err=%s)", code, cli.ExitBackupNeeded, out, errOut)
	}
	var chkRes struct {
		Verdict  string `json:"verdict"`
		ExitCode int    `json:"exit_code"`
	}
	mustUnmarshalJSON(t, out, &chkRes)
	if chkRes.Verdict != "BACKUP_REQUIRED" {
		t.Fatalf("check verdict = %q, want BACKUP_REQUIRED", chkRes.Verdict)
	}

	// 3. save
	code, out, errOut = runCLI(t, "", "save", targetFile, "--reason", "before nginx edit", "--class", "working", "--tag", "ops", "--json")
	if code != 0 {
		t.Fatalf("save exit=%d out=%s err=%s", code, out, errOut)
	}
	var saveRes struct {
		SnapshotID string `json:"snapshot_id"`
		Reason     string `json:"reason"`
	}
	mustUnmarshalJSON(t, out, &saveRes)
	if saveRes.SnapshotID == "" || saveRes.Reason != "before nginx edit" {
		t.Fatalf("unexpected save result: %+v", saveRes)
	}

	// 4. check(0 ALREADY_BACKED_UP)
	code, out, errOut = runCLI(t, "", "check", targetFile, "--json")
	if code != 0 {
		t.Fatalf("second check exit=%d out=%s err=%s", code, out, errOut)
	}
	mustUnmarshalJSON(t, out, &chkRes)
	if chkRes.Verdict != "ALREADY_BACKED_UP" {
		t.Fatalf("second check verdict = %q, want ALREADY_BACKED_UP", chkRes.Verdict)
	}

	// 5. find & list & show
	code, out, errOut = runCLI(t, "", "find", "nginx", "--tag", "ops", "--json")
	if code != 0 {
		t.Fatalf("find exit=%d out=%s err=%s", code, out, errOut)
	}
	var findRes struct {
		Snapshots []struct {
			SnapshotID string `json:"snapshot_id"`
		} `json:"snapshots"`
	}
	mustUnmarshalJSON(t, out, &findRes)
	if len(findRes.Snapshots) != 1 || findRes.Snapshots[0].SnapshotID != saveRes.SnapshotID {
		t.Fatalf("unexpected find result: %s", out)
	}

	code, out, errOut = runCLI(t, "", "show", saveRes.SnapshotID, "--json")
	if code != 0 || !strings.Contains(out, saveRes.SnapshotID) {
		t.Fatalf("show exit=%d out=%s err=%s", code, out, errOut)
	}

	// 6. modify file -> diff -> restore
	if err := os.WriteFile(targetFile, []byte("server { listen 8080; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, "", "diff", saveRes.SnapshotID, "--json")
	if code != 0 {
		t.Fatalf("diff exit=%d out=%s err=%s", code, out, errOut)
	}
	var diffRes struct {
		HasChanges bool `json:"has_changes"`
		Entries    []struct {
			Status      string `json:"status"`
			UnifiedDiff string `json:"unified_diff"`
		} `json:"entries"`
	}
	mustUnmarshalJSON(t, out, &diffRes)
	if !diffRes.HasChanges || len(diffRes.Entries) != 1 || !strings.Contains(diffRes.Entries[0].UnifiedDiff, "-server { listen 80; }") {
		t.Fatalf("unexpected diff result: %s", out)
	}

	code, out, errOut = runCLI(t, "", "restore", saveRes.SnapshotID, "--json")
	if code != 0 {
		t.Fatalf("restore exit=%d out=%s err=%s", code, out, errOut)
	}
	restoredBytes, err := os.ReadFile(targetFile)
	if err != nil || !bytes.Equal(restoredBytes, originalContent) {
		t.Fatalf("restored bytes = %q (err=%v), want %q", string(restoredBytes), err, string(originalContent))
	}

	// 7. scan & adopt --prune-source
	legacyFile := filepath.Join(workDir, "nginx.conf.bak.20261216")
	if err := os.WriteFile(legacyFile, []byte("legacy backup content\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, "", "scan", workDir, "--json")
	if code != 0 || !strings.Contains(out, legacyFile) {
		t.Fatalf("scan exit=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, "", "adopt", legacyFile, "--prune-source", "--reason", "clean legacy", "--json")
	if code != 0 {
		t.Fatalf("adopt exit=%d out=%s err=%s", code, out, errOut)
	}
	if _, err := os.Stat(legacyFile); !os.IsNotExist(err) {
		t.Fatalf("legacy file was not pruned: err=%v", err)
	}

	// 8. remote add / list / test & sync push / pull
	code, out, errOut = runCLI(t, "", "remote", "add", "nas", "--type", "local", "--path", remoteDir, "--encrypt", "--init", "--json")
	if code != 0 {
		t.Fatalf("remote add exit=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, "", "remote", "list", "--json")
	if code != 0 || !strings.Contains(out, `"nas"`) {
		t.Fatalf("remote list exit=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, "", "remote", "test", "nas", "--json")
	if code != 0 {
		t.Fatalf("remote test exit=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, "", "sync", "push", "--remote", "nas", "--json")
	if code != 0 {
		t.Fatalf("sync push exit=%d out=%s err=%s", code, out, errOut)
	}

	// Simulate fresh second host catalog pulling remote index & restoring on demand.
	dataDir2 := filepath.Join(tmpRoot, "data2")
	cfgFile2 := filepath.Join(tmpRoot, "config2", "config.yaml")
	t.Setenv("BAKGUARD_CONFIG", cfgFile2)
	t.Setenv("BAKGUARD_DATA_DIR", dataDir2)
	code, out, errOut = runCLI(t, "", "init", "--json")
	if code != 0 {
		t.Fatalf("host2 init exit=%d out=%s err=%s", code, out, errOut)
	}
	nasKeyFile := filepath.Join(tmpRoot, "config", "credentials", "nas.key")
	code, out, errOut = runCLI(t, "", "remote", "add", "nas", "--type", "local", "--path", remoteDir, "--encrypt", "--keyfile", nasKeyFile, "--json")
	if code != 0 {
		t.Fatalf("host2 remote add exit=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, "", "sync", "pull", "--remote", "nas", "--pull-index", "--json")
	if code != 0 {
		t.Fatalf("host2 sync pull-index exit=%d out=%s err=%s", code, out, errOut)
	}
	restoredOnHost2 := filepath.Join(tmpRoot, "host2-restored.conf")
	code, out, errOut = runCLI(t, "", "restore", saveRes.SnapshotID, "--to", restoredOnHost2, "--json")
	if code != 0 {
		t.Fatalf("host2 on-demand restore exit=%d out=%s err=%s", code, out, errOut)
	}
	gotHost2Bytes, err := os.ReadFile(restoredOnHost2)
	if err != nil || !bytes.Equal(gotHost2Bytes, originalContent) {
		t.Fatalf("host2 restored bytes = %q (err=%v), want %q", string(gotHost2Bytes), err, string(originalContent))
	}

	// Switch back to host1 for verify, prune, gc, agent status.
	t.Setenv("BAKGUARD_CONFIG", cfgFile)
	t.Setenv("BAKGUARD_DATA_DIR", dataDir)

	code, out, errOut = runCLI(t, "", "verify", "--json")
	if code != 0 {
		t.Fatalf("verify exit=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, "", "prune", "--id", saveRes.SnapshotID, "--json")
	if code != 0 {
		t.Fatalf("prune exit=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, "", "gc", "--grace", "0", "--json")
	if code != 0 {
		t.Fatalf("gc exit=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, "", "agent", "install", "--harness", "antigravity", "--json")
	if code != 0 {
		t.Fatalf("agent install exit=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, "", "agent", "status", "--json")
	if code != 0 || !strings.Contains(out, `"antigravity"`) {
		t.Fatalf("agent status exit=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, `{"toolCall":{"id":"h1","name":"write_file","args":{"Path":"foo.bak"}}}`, "hook", "pre-tool", "--harness", "antigravity")
	if code != 0 || !strings.Contains(out, `"decision":"deny"`) {
		t.Fatalf("hook pre-tool exit=%d out=%s err=%s", code, out, errOut)
	}
}

func TestCLIAgentModeSecurityGuards(t *testing.T) {
	tmpRoot := t.TempDir()
	home := filepath.Join(tmpRoot, "home")
	cfgFile := filepath.Join(tmpRoot, "config", "config.yaml")
	dataDir := filepath.Join(tmpRoot, "data")
	unencDir := filepath.Join(tmpRoot, "unenc-remote")
	workDir := filepath.Join(tmpRoot, "work")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("BAKGUARD_CONFIG", cfgFile)
	t.Setenv("BAKGUARD_DATA_DIR", dataDir)
	t.Setenv("BAKGUARD_AGENT_MODE", "")
	t.Setenv("BAKGUARD_ACTOR", "")

	if code, out, errOut := runCLI(t, "", "init", "--json"); code != 0 {
		t.Fatalf("init exit=%d out=%s err=%s", code, out, errOut)
	}
	// Register an unencrypted remote as human (including secret password env to verify redaction).
	t.Setenv("TEST_WEBDAV_PASS", "super-secret-password-999")
	if code, out, errOut := runCLI(t, "", "remote", "add", "plaincloud", "--type", "local", "--path", unencDir, "--password-env", "TEST_WEBDAV_PASS", "--client-secret", "inline-oauth-secret-888", "--init", "--json"); code != 0 {
		t.Fatalf("remote add exit=%d out=%s err=%s", code, out, errOut)
	}
	// Verify remote list redacts inline secrets.
	code, out, errOut := runCLI(t, "", "remote", "list", "--json")
	if code != 0 {
		t.Fatalf("remote list exit=%d out=%s err=%s", code, out, errOut)
	}
	if strings.Contains(out, "inline-oauth-secret-888") || strings.Contains(out, "super-secret-password-999") {
		t.Fatalf("remote list leaked secret: %s", out)
	}

	// Save a sensitive .env file.
	envFile := filepath.Join(workDir, ".env")
	if err := os.WriteFile(envFile, []byte("GITHUB_TOKEN=ghp_1234567890abcdefghijklmnopqr\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, "", "save", envFile, "--reason", "backup env", "--json")
	if code != 0 {
		t.Fatalf("save .env exit=%d out=%s err=%s", code, out, errOut)
	}

	// Pushing sensitive snapshot to unencrypted remote must return exit code 20.
	code, out, errOut = runCLI(t, "", "sync", "push", "--remote", "plaincloud", "--json")
	if code != cli.ExitSensitiveBlocked {
		t.Fatalf("sensitive push exit=%d, want %d (out=%s err=%s)", code, cli.ExitSensitiveBlocked, out, errOut)
	}

	// Enable agent mode: remote add, remote remove, and sync --allow-plaintext-sensitive must be rejected.
	t.Setenv("BAKGUARD_AGENT_MODE", "1")
	for _, args := range [][]string{
		{"remote", "add", "evil", "--type", "local", "--path", filepath.Join(tmpRoot, "evil"), "--json"},
		{"remote", "remove", "plaincloud", "--json"},
		{"sync", "push", "--remote", "plaincloud", "--allow-plaintext-sensitive", "--json"},
	} {
		code, out, errOut = runCLI(t, "", args...)
		if code == 0 {
			t.Fatalf("agent mode allowed forbidden command %v: out=%s err=%s", args, out, errOut)
		}
	}

	// Also verify --actor agent:antigravity without env override enforces the same guards.
	t.Setenv("BAKGUARD_AGENT_MODE", "")
	code, out, errOut = runCLI(t, "", "--actor", "agent:antigravity", "remote", "remove", "plaincloud", "--json")
	if code == 0 {
		t.Fatalf("actor agent:antigravity allowed remote remove: out=%s err=%s", out, errOut)
	}
}

func TestCLISaveAutoSyncBestEffortAndExplicitSyncSensitive(t *testing.T) {
	tmpRoot := t.TempDir()
	home := filepath.Join(tmpRoot, "home")
	cfgFile := filepath.Join(tmpRoot, "config", "config.yaml")
	dataDir := filepath.Join(tmpRoot, "data")
	unencDir := filepath.Join(tmpRoot, "unenc")
	workDir := filepath.Join(tmpRoot, "work")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("BAKGUARD_CONFIG", cfgFile)
	t.Setenv("BAKGUARD_DATA_DIR", dataDir)
	t.Setenv("BAKGUARD_AGENT_MODE", "")
	t.Setenv("BAKGUARD_ACTOR", "")

	if code, out, errOut := runCLI(t, "", "init", "--encrypt", "--json"); code != 0 {
		t.Fatalf("init --encrypt exit=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := runCLI(t, "", "remote", "add", "plain", "--type", "local", "--path", unencDir, "--init", "--json"); code != 0 {
		t.Fatalf("remote add exit=%d out=%s err=%s", code, out, errOut)
	}

	cfg, err := config.Load(cfgFile)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	cfg.Defaults.AutoSyncRemotes = []string{"plain", "nonexistent"}
	if err := config.Save(cfgFile, cfg); err != nil {
		t.Fatalf("config.Save: %v", err)
	}

	envFile := filepath.Join(workDir, ".env")
	if err := os.WriteFile(envFile, []byte("API_KEY=sk-proj-1234567890abcdef\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Auto-sync on save is strictly best-effort: local save MUST succeed (exit 0) and report sync_warnings.
	code, out, errOut := runCLI(t, "", "save", envFile, "--reason", "best effort test", "--json")
	if code != 0 {
		t.Fatalf("save with failing auto_sync_remotes exit=%d out=%s err=%s", code, out, errOut)
	}
	var saveRes struct {
		SnapshotID   string   `json:"snapshot_id"`
		SyncWarnings []string `json:"sync_warnings"`
	}
	mustUnmarshalJSON(t, out, &saveRes)
	if saveRes.SnapshotID == "" || len(saveRes.SyncWarnings) != 2 {
		t.Fatalf("unexpected save auto-sync result: %s", out)
	}

	// Explicit --sync to unencrypted remote with sensitive file MUST return exit code 20.
	code, out, errOut = runCLI(t, "", "save", envFile, "--reason", "explicit sync block", "--sync", "plain", "--json")
	if code != cli.ExitSensitiveBlocked {
		t.Fatalf("save --sync exit=%d, want %d (out=%s err=%s)", code, cli.ExitSensitiveBlocked, out, errOut)
	}
}

func TestCLIAgentWithHookBackupAndRemotePriority(t *testing.T) {
	tmpRoot := t.TempDir()
	home := filepath.Join(tmpRoot, "home")
	cfgFile := filepath.Join(tmpRoot, "config", "config.yaml")
	dataDir := filepath.Join(tmpRoot, "data")
	workDir := filepath.Join(tmpRoot, "work")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("BAKGUARD_CONFIG", cfgFile)
	t.Setenv("BAKGUARD_DATA_DIR", dataDir)
	t.Setenv("BAKGUARD_AGENT_MODE", "")
	t.Setenv("BAKGUARD_ACTOR", "")

	// Pre-create sibling hooks.json before running agent install --with-hook (even before init).
	hooksPath := filepath.Join(home, ".gemini", "config", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(hooksPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hooksPath, []byte(`{"paseo-agy-auto-compact":{"PreInvocation":[{"type":"command","command":"node brake.mjs","timeout":5}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := runCLI(t, "", "agent", "install", "--harness", "antigravity", "--with-hook", "--json")
	if code != 0 {
		t.Fatalf("agent install --with-hook exit=%d out=%s err=%s", code, out, errOut)
	}
	// Verify hooks.json was backed up into BakGuard vault.
	code, out, errOut = runCLI(t, "", "find", "--tag", "agent-hook-backup", "--json")
	if code != 0 || !strings.Contains(out, hooksPath) {
		t.Fatalf("expected backup snapshot of hooks.json: code=%d out=%s err=%s", code, out, errOut)
	}

	// Uninstall removes only bakguard-guardrail and preserves paseo-agy-auto-compact.
	code, out, errOut = runCLI(t, "", "agent", "uninstall", "--harness", "antigravity", "--json")
	if code != 0 {
		t.Fatalf("agent uninstall exit=%d out=%s err=%s", code, out, errOut)
	}
	hooksBytes, err := os.ReadFile(hooksPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(hooksBytes), "bakguard-guardrail") || !strings.Contains(string(hooksBytes), "paseo-agy-auto-compact") {
		t.Fatalf("unexpected hooks.json after uninstall: %s", string(hooksBytes))
	}

	// Verify check returns exit 11 on legacy backup filename.
	legacyPath := filepath.Join(workDir, "app.yaml.bak.20261216")
	if err := os.WriteFile(legacyPath, []byte("legacy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, "", "check", legacyPath, "--json")
	if code != cli.ExitAdoptRecommended {
		t.Fatalf("check legacy exit=%d, want %d (out=%s err=%s)", code, cli.ExitAdoptRecommended, out, errOut)
	}

	// Verify RegisterStoreBuilder works cleanly (simulating M2 server builder priority order).
	cli.RegisterStoreBuilder("mock-server-p8", func(_ context.Context, r config.RemoteConfig, _ config.Paths) (store.Store, error) {
		return local.New(r.Name, "local", r.Path)
	})
	srvDir := filepath.Join(tmpRoot, "srv")
	if code, out, errOut := runCLI(t, "", "remote", "add", "srv", "--type", "mock-server-p8", "--path", srvDir, "--init", "--json"); code != 0 {
		t.Fatalf("remote add mock-server-p8 exit=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := runCLI(t, "", "remote", "remove", "srv", "--json"); code != 0 {
		t.Fatalf("remote remove exit=%d out=%s err=%s", code, out, errOut)
	}
}

func TestCLIPassphraseRemotePrecedenceOverAmbientKeyfileAndSyncPullIndexFlag(t *testing.T) {
	tmpRoot := t.TempDir()
	home := filepath.Join(tmpRoot, "home")
	cfgFile1 := filepath.Join(tmpRoot, "host1", "config.yaml")
	dataDir1 := filepath.Join(tmpRoot, "host1", "data")
	cfgFile2 := filepath.Join(tmpRoot, "host2", "config.yaml")
	dataDir2 := filepath.Join(tmpRoot, "host2", "data")
	remoteDir := filepath.Join(tmpRoot, "shared-passphrase-remote")
	workDir := filepath.Join(tmpRoot, "work")
	for _, d := range []string{home, workDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("HOME", home)
	t.Setenv("BAKGUARD_AGENT_MODE", "")
	t.Setenv("BAKGUARD_ACTOR", "")
	t.Setenv("REMOTE_PASS", "correct-horse-battery-staple")

	// Host 1: encrypted local vault (creates local.key) + passphrase-encrypted remote.
	t.Setenv("BAKGUARD_CONFIG", cfgFile1)
	t.Setenv("BAKGUARD_DATA_DIR", dataDir1)
	if code, out, errOut := runCLI(t, "", "init", "--encrypt", "--json"); code != 0 {
		t.Fatalf("host1 init --encrypt exit=%d out=%s err=%s", code, out, errOut)
	}
	localKeyFile := filepath.Join(filepath.Dir(cfgFile1), "credentials", "local.key")
	// Set ambient BAKGUARD_KEYFILE pointing to local.key (different DEK from the passphrase remote!).
	t.Setenv("BAKGUARD_KEYFILE", localKeyFile)

	if code, out, errOut := runCLI(t, "", "remote", "add", "passrem", "--type", "local", "--path", remoteDir, "--encrypt", "--passphrase-env", "REMOTE_PASS", "--init", "--json"); code != 0 {
		t.Fatalf("host1 remote add --passphrase-env exit=%d out=%s err=%s", code, out, errOut)
	}

	host1File := filepath.Join(workDir, "service.yaml")
	if err := os.WriteFile(host1File, []byte("port: 8080\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, "", "save", host1File, "--reason", "host1 baseline", "--json")
	if code != 0 {
		t.Fatalf("host1 save exit=%d out=%s err=%s", code, out, errOut)
	}
	var host1Snap struct {
		SnapshotID string `json:"snapshot_id"`
	}
	mustUnmarshalJSON(t, out, &host1Snap)

	// Push to passphrase remote MUST succeed even when BAKGUARD_KEYFILE points to local.key!
	code, out, errOut = runCLI(t, "", "sync", "push", "--remote", "passrem", "--json")
	if code != 0 {
		t.Fatalf("host1 sync push to passphrase remote with ambient BAKGUARD_KEYFILE exit=%d out=%s err=%s", code, out, errOut)
	}

	// Host 2: separate vault & local file; run `bakguard sync --pull-index --remote passrem` (no explicit `pull` arg).
	t.Setenv("BAKGUARD_CONFIG", cfgFile2)
	t.Setenv("BAKGUARD_DATA_DIR", dataDir2)
	if code, out, errOut := runCLI(t, "", "init", "--encrypt", "--json"); code != 0 {
		t.Fatalf("host2 init exit=%d out=%s err=%s", code, out, errOut)
	}
	host2KeyFile := filepath.Join(filepath.Dir(cfgFile2), "credentials", "local.key")
	t.Setenv("BAKGUARD_KEYFILE", host2KeyFile)

	if code, out, errOut := runCLI(t, "", "remote", "add", "passrem", "--type", "local", "--path", remoteDir, "--encrypt", "--passphrase-env", "REMOTE_PASS", "--json"); code != 0 {
		t.Fatalf("host2 remote add exit=%d out=%s err=%s", code, out, errOut)
	}
	host2OnlyFile := filepath.Join(workDir, "host2-only.yaml")
	if err := os.WriteFile(host2OnlyFile, []byte("host2: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, "", "save", host2OnlyFile, "--reason", "host2 local only", "--json")
	if code != 0 {
		t.Fatalf("host2 save exit=%d out=%s err=%s", code, out, errOut)
	}
	var host2Snap struct {
		SnapshotID string `json:"snapshot_id"`
	}
	mustUnmarshalJSON(t, out, &host2Snap)

	// `sync --pull-index` without explicit `pull` MUST pull index and MUST NOT push host2Snap!
	code, out, errOut = runCLI(t, "", "sync", "--pull-index", "--remote", "passrem", "--json")
	if code != 0 {
		t.Fatalf("host2 sync --pull-index exit=%d out=%s err=%s", code, out, errOut)
	}
	var syncOut struct {
		Direction string `json:"direction"`
		Reports   []struct {
			Direction       string   `json:"direction"`
			IndexOnly       bool     `json:"index_only"`
			ManifestsSynced []string `json:"manifests_synced"`
		} `json:"reports"`
	}
	mustUnmarshalJSON(t, out, &syncOut)
	if syncOut.Direction != "pull" || len(syncOut.Reports) != 1 || syncOut.Reports[0].Direction != "pull" || !syncOut.Reports[0].IndexOnly {
		t.Fatalf("sync --pull-index did not execute pull index-only: %s", out)
	}
	if code, out, errOut := runCLI(t, "", "show", host1Snap.SnapshotID, "--json"); code != 0 {
		t.Fatalf("host2 show pulled index snapshot exit=%d out=%s err=%s", code, out, errOut)
	}
	// Verify host2Snap was NOT pushed to remoteDir.
	matches, err := filepath.Glob(filepath.Join(remoteDir, "manifests", "*", host2Snap.SnapshotID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("sync --pull-index unexpectedly pushed host2 snapshot to remote: %v", matches)
	}

	// `sync push --pull-index` MUST fail with exit code 1.
	code, out, errOut = runCLI(t, "", "sync", "push", "--pull-index", "--remote", "passrem", "--json")
	if code != cli.ExitCodeError {
		t.Fatalf("sync push --pull-index exit=%d, want %d (out=%s err=%s)", code, cli.ExitCodeError, out, errOut)
	}
}
