package policy_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/policy"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available")
	}
	dir := t.TempDir()
	runGit(t, dir, "init")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "user.name", "BakGuard Test")
	return dir
}

func writeTestFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func openTestCatalog(t *testing.T) *catalog.Catalog {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "catalog.db")
	cat, err := catalog.Open(dbPath)
	if err != nil {
		t.Fatalf("open catalog: %v", err)
	}
	t.Cleanup(func() { _ = cat.Close() })
	return cat
}

func insertSnapshot(t *testing.T, cat *catalog.Catalog, snapID, sourcePath, sourceType, contentHash string, expiresAt *time.Time) {
	t.Helper()
	absPath, err := filepath.Abs(sourcePath)
	if err != nil {
		t.Fatalf("abs path: %v", err)
	}
	m := &cas.ManifestV1{
		SchemaVersion:  cas.SchemaVersion,
		SnapshotID:     snapID,
		CreatedAt:      time.Now().UTC().Add(-1 * time.Hour),
		HostID:         "host-1",
		Hostname:       "test-host",
		OS:             "darwin",
		SourcePath:     absPath,
		SourceType:     sourceType,
		RetentionClass: cas.RetentionWorking,
		ExpiresAt:      expiresAt,
		ContentHash:    contentHash,
		TotalSize:      10,
		FileCount:      1,
	}
	if err := cat.UpsertSnapshot(m, true); err != nil {
		t.Fatalf("upsert snapshot: %v", err)
	}
}

func TestCheckVerdictsAllSixCases(t *testing.T) {
	repo := initTestGitRepo(t)
	cat := openTestCatalog(t)
	now := time.Now().UTC()
	future := now.Add(24 * time.Hour)
	past := now.Add(-24 * time.Hour)

	// Committed tracked files + .gitignore.
	cleanFile := filepath.Join(repo, "clean.go")
	dirtyFile := filepath.Join(repo, "dirty.go")
	backedUpFile := filepath.Join(repo, "backed_up.txt")
	expiredFile := filepath.Join(repo, "expired.txt")
	gitignoreFile := filepath.Join(repo, ".gitignore")

	writeTestFile(t, cleanFile, []byte("package main\nfunc clean() {}\n"))
	writeTestFile(t, dirtyFile, []byte("package main\nfunc dirty() {}\n"))
	writeTestFile(t, backedUpFile, []byte("already backed up content\n"))
	writeTestFile(t, expiredFile, []byte("expired snapshot content\n"))
	writeTestFile(t, gitignoreFile, []byte(".env\n*.ignored\n"))

	runGit(t, repo, "add", "clean.go", "dirty.go", "backed_up.txt", "expired.txt", ".gitignore")
	runGit(t, repo, "commit", "-m", "initial commit")

	// Modify dirtyFile so it's tracked + dirty.
	writeTestFile(t, dirtyFile, []byte("package main\nfunc dirty() { println(1) }\n"))

	// Untracked and gitignored files.
	untrackedFile := filepath.Join(repo, "notes.txt")
	ignoredEnvFile := filepath.Join(repo, ".env")
	legacyFile := filepath.Join(repo, "config.yaml.bak.20261215")
	writeTestFile(t, untrackedFile, []byte("untracked notes\n"))
	writeTestFile(t, ignoredEnvFile, []byte("DB_PASSWORD=supersecretvalue\n"))
	writeTestFile(t, legacyFile, []byte("old config\n"))

	// Record unexpired snapshot for backedUpFile and expired snapshot for expiredFile.
	backedHash, err := policy.ComputeContentHash(backedUpFile, nil)
	if err != nil {
		t.Fatalf("ComputeContentHash: %v", err)
	}
	insertSnapshot(t, cat, "01TESTBACKEDUP000000000001", backedUpFile, "file", backedHash, &future)

	expiredHash, err := policy.ComputeContentHash(expiredFile, nil)
	if err != nil {
		t.Fatalf("ComputeContentHash: %v", err)
	}
	insertSnapshot(t, cat, "01TESTEXPIRED0000000000001", expiredFile, "file", expiredHash, &past)

	// Non-git temp dir file.
	nonGitDir := t.TempDir()
	outsideFile := filepath.Join(nonGitDir, "hooks.json")
	writeTestFile(t, outsideFile, []byte(`{"hook": true}`))

	// 1. SKIP (0)
	res, err := policy.Check(cleanFile, cat, now)
	if err != nil {
		t.Fatalf("Check cleanFile: %v", err)
	}
	if res.Verdict != policy.VerdictSkip || res.ExitCode != 0 || res.Verdict.ExitCode() != 0 {
		t.Fatalf("cleanFile: got verdict=%s exit=%d, want SKIP/0", res.Verdict, res.ExitCode)
	}
	if !res.Git.IsRepo || !res.Git.FileTracked || res.Git.Dirty {
		t.Fatalf("cleanFile git meta unexpected: %+v", res.Git)
	}

	// 2. ALREADY_BACKED_UP (0)
	res, err = policy.Check(backedUpFile, cat, now)
	if err != nil {
		t.Fatalf("Check backedUpFile: %v", err)
	}
	if res.Verdict != policy.VerdictAlreadyBackedUp || res.ExitCode != 0 {
		t.Fatalf("backedUpFile: got verdict=%s exit=%d, want ALREADY_BACKED_UP/0", res.Verdict, res.ExitCode)
	}
	if res.ExistingSnapshotID != "01TESTBACKEDUP000000000001" {
		t.Fatalf("backedUpFile: got ExistingSnapshotID=%q, want 01TESTBACKEDUP000000000001", res.ExistingSnapshotID)
	}

	// Expired snapshot should NOT return ALREADY_BACKED_UP; clean tracked file falls back to SKIP.
	res, err = policy.Check(expiredFile, cat, now)
	if err != nil {
		t.Fatalf("Check expiredFile: %v", err)
	}
	if res.Verdict != policy.VerdictSkip {
		t.Fatalf("expiredFile: got verdict=%s, want SKIP", res.Verdict)
	}

	// 3. OPTIONAL_EPHEMERAL (0)
	res, err = policy.Check(dirtyFile, cat, now)
	if err != nil {
		t.Fatalf("Check dirtyFile: %v", err)
	}
	if res.Verdict != policy.VerdictOptionalEphemeral || res.ExitCode != 0 {
		t.Fatalf("dirtyFile: got verdict=%s exit=%d, want OPTIONAL_EPHEMERAL/0", res.Verdict, res.ExitCode)
	}
	if !res.Git.IsRepo || !res.Git.FileTracked || !res.Git.Dirty {
		t.Fatalf("dirtyFile git meta unexpected: %+v", res.Git)
	}

	// 4a. BACKUP_RECOMMENDED (10) - untracked
	res, err = policy.Check(untrackedFile, cat, now)
	if err != nil {
		t.Fatalf("Check untrackedFile: %v", err)
	}
	if res.Verdict != policy.VerdictBackupRecommended || res.ExitCode != 10 {
		t.Fatalf("untrackedFile: got verdict=%s exit=%d, want BACKUP_RECOMMENDED/10", res.Verdict, res.ExitCode)
	}
	if !res.Git.IsRepo || res.Git.FileTracked {
		t.Fatalf("untrackedFile git meta unexpected: %+v", res.Git)
	}

	// 4b. BACKUP_RECOMMENDED (10) - gitignored & sensitive
	res, err = policy.Check(ignoredEnvFile, cat, now)
	if err != nil {
		t.Fatalf("Check ignoredEnvFile: %v", err)
	}
	if res.Verdict != policy.VerdictBackupRecommended || res.ExitCode != 10 {
		t.Fatalf("ignoredEnvFile: got verdict=%s exit=%d, want BACKUP_RECOMMENDED/10", res.Verdict, res.ExitCode)
	}
	if !res.Git.IsRepo || !res.Git.FileIgnored || !res.Sensitive {
		t.Fatalf("ignoredEnvFile unexpected flags: git=%+v sensitive=%v", res.Git, res.Sensitive)
	}

	// 5. BACKUP_REQUIRED (10) - outside git repo (also test nil lookup)
	res, err = policy.Check(outsideFile, nil, now)
	if err != nil {
		t.Fatalf("Check outsideFile: %v", err)
	}
	if res.Verdict != policy.VerdictBackupRequired || res.ExitCode != 10 {
		t.Fatalf("outsideFile: got verdict=%s exit=%d, want BACKUP_REQUIRED/10", res.Verdict, res.ExitCode)
	}
	if res.Git.IsRepo {
		t.Fatalf("outsideFile: expected IsRepo=false, got %+v", res.Git)
	}

	// 6. ADOPT_RECOMMENDED (11) - legacy backup file
	res, err = policy.Check(legacyFile, cat, now)
	if err != nil {
		t.Fatalf("Check legacyFile: %v", err)
	}
	if res.Verdict != policy.VerdictAdoptRecommended || res.ExitCode != 11 {
		t.Fatalf("legacyFile: got verdict=%s exit=%d, want ADOPT_RECOMMENDED/11", res.Verdict, res.ExitCode)
	}

	// Legacy file that IS already backed up should return ALREADY_BACKED_UP (0).
	legacyHash, err := policy.ComputeContentHash(legacyFile, nil)
	if err != nil {
		t.Fatalf("ComputeContentHash legacyFile: %v", err)
	}
	insertSnapshot(t, cat, "01TESTLEGACYBACKEDUP000001", legacyFile, "file", legacyHash, &future)
	res, err = policy.Check(legacyFile, cat, now)
	if err != nil {
		t.Fatalf("Check backed-up legacyFile: %v", err)
	}
	if res.Verdict != policy.VerdictAlreadyBackedUp || res.ExitCode != 0 {
		t.Fatalf("backed-up legacyFile: got verdict=%s exit=%d, want ALREADY_BACKED_UP/0", res.Verdict, res.ExitCode)
	}
}

func TestInspectGitMissingBinaryAndUnbornRepo(t *testing.T) {
	// Unborn git repository (0 commits, staged file).
	repo := initTestGitRepo(t)
	stagedFile := filepath.Join(repo, "staged.go")
	writeTestFile(t, stagedFile, []byte("package main\n"))
	runGit(t, repo, "add", "staged.go")

	res, err := policy.Check(stagedFile, nil, time.Now().UTC())
	if err != nil {
		t.Fatalf("Check stagedFile in unborn repo: %v", err)
	}
	if !res.Git.IsRepo || !res.Git.FileTracked || !res.Git.Dirty || res.Verdict != policy.VerdictOptionalEphemeral {
		t.Fatalf("unborn staged file unexpected result: %+v", res)
	}

	// Missing git binary in PATH should gracefully degrade to IsRepo: false.
	t.Setenv("PATH", "")
	meta, root, err := policy.InspectGit(stagedFile)
	if err != nil {
		t.Fatalf("InspectGit without git binary: %v", err)
	}
	if meta.IsRepo || root != "" {
		t.Fatalf("InspectGit without git binary: got (%+v, %q), want IsRepo=false", meta, root)
	}
}

func TestCheckDirectoryAggregatePrecedence(t *testing.T) {
	now := time.Now().UTC()
	future := now.Add(24 * time.Hour)
	cat := openTestCatalog(t)

	// Part 1: Incremental precedence inside a git repository:
	// SKIP < ALREADY_BACKED_UP < OPTIONAL_EPHEMERAL < ADOPT_RECOMMENDED < BACKUP_RECOMMENDED
	repo := initTestGitRepo(t)
	sub := filepath.Join(repo, "app")
	clean := filepath.Join(sub, "clean.go")
	dirty := filepath.Join(sub, "dirty.go")
	backed := filepath.Join(sub, "backed.go")
	writeTestFile(t, filepath.Join(repo, ".gitignore"), []byte(".env\n"))
	writeTestFile(t, clean, []byte("package app\nfunc a() {}\n"))
	writeTestFile(t, dirty, []byte("package app\nfunc b() {}\n"))
	writeTestFile(t, backed, []byte("package app\nfunc c() {}\n"))
	// Excluded directories should be ignored by directory walk.
	writeTestFile(t, filepath.Join(sub, "node_modules", "pkg", "index.js"), []byte("module.exports = {}\n"))

	runGit(t, repo, "add", ".gitignore", "app/clean.go", "app/dirty.go", "app/backed.go")
	runGit(t, repo, "commit", "-m", "init app")

	// Initially all committed tracked files -> SKIP.
	res, err := policy.Check(sub, cat, now)
	if err != nil {
		t.Fatalf("Check clean dir: %v", err)
	}
	if res.Verdict != policy.VerdictSkip {
		t.Fatalf("clean dir: got %s, want SKIP", res.Verdict)
	}
	if len(res.Files) != 3 {
		t.Fatalf("clean dir: got %d files (excludes should be skipped), want 3", len(res.Files))
	}

	// Add unexpired snapshot for backed.go -> ALREADY_BACKED_UP > SKIP.
	backedHash, err := policy.ComputeContentHash(backed, nil)
	if err != nil {
		t.Fatalf("ComputeContentHash: %v", err)
	}
	insertSnapshot(t, cat, "01DIRBACKED000000000000001", backed, "file", backedHash, &future)

	res, err = policy.Check(sub, cat, now)
	if err != nil {
		t.Fatalf("Check dir with backed file: %v", err)
	}
	if res.Verdict != policy.VerdictAlreadyBackedUp {
		t.Fatalf("dir with backed file: got %s, want ALREADY_BACKED_UP", res.Verdict)
	}

	// Dirty tracked file -> OPTIONAL_EPHEMERAL > ALREADY_BACKED_UP.
	writeTestFile(t, dirty, []byte("package app\nfunc b() { _ = 1 }\n"))
	res, err = policy.Check(sub, cat, now)
	if err != nil {
		t.Fatalf("Check dir with dirty file: %v", err)
	}
	if res.Verdict != policy.VerdictOptionalEphemeral {
		t.Fatalf("dir with dirty file: got %s, want OPTIONAL_EPHEMERAL", res.Verdict)
	}

	// Add legacy file -> ADOPT_RECOMMENDED > OPTIONAL_EPHEMERAL.
	legacy := filepath.Join(sub, "settings.json.bak_20261203")
	writeTestFile(t, legacy, []byte(`{"a":1}`))
	res, err = policy.Check(sub, cat, now)
	if err != nil {
		t.Fatalf("Check dir with legacy file: %v", err)
	}
	if res.Verdict != policy.VerdictAdoptRecommended || res.ExitCode != 11 {
		t.Fatalf("dir with legacy file: got %s/%d, want ADOPT_RECOMMENDED/11", res.Verdict, res.ExitCode)
	}

	// Add gitignored .env -> BACKUP_RECOMMENDED > ADOPT_RECOMMENDED, and Sensitive = true.
	envFile := filepath.Join(sub, ".env")
	writeTestFile(t, envFile, []byte("API_KEY=my_real_secret_key_123\n"))
	res, err = policy.Check(sub, cat, now)
	if err != nil {
		t.Fatalf("Check dir with .env: %v", err)
	}
	if res.Verdict != policy.VerdictBackupRecommended || res.ExitCode != 10 {
		t.Fatalf("dir with .env: got %s/%d, want BACKUP_RECOMMENDED/10", res.Verdict, res.ExitCode)
	}
	if !res.Sensitive || len(res.SensitivityReasons) == 0 {
		t.Fatalf("dir with .env: expected Sensitive=true with reasons, got %v %v", res.Sensitive, res.SensitivityReasons)
	}

	// Saving the whole directory produces ALREADY_BACKED_UP on subsequent Check.
	dirHash, err := policy.ComputeContentHash(sub, policy.DefaultExcludes)
	if err != nil {
		t.Fatalf("ComputeContentHash dir: %v", err)
	}
	insertSnapshot(t, cat, "01DIRWHOLE0000000000000001", sub, "dir", dirHash, &future)
	res, err = policy.Check(sub, cat, now)
	if err != nil {
		t.Fatalf("Check backed-up dir: %v", err)
	}
	if res.Verdict != policy.VerdictAlreadyBackedUp || res.ExistingSnapshotID != "01DIRWHOLE0000000000000001" {
		t.Fatalf("backed-up dir: got %s (%q), want ALREADY_BACKED_UP", res.Verdict, res.ExistingSnapshotID)
	}

	// Part 2: Non-git directory -> BACKUP_REQUIRED (highest precedence).
	nonGit := t.TempDir()
	writeTestFile(t, filepath.Join(nonGit, "plain.txt"), []byte("hello\n"))
	writeTestFile(t, filepath.Join(nonGit, "old.bak"), []byte("legacy\n"))
	res, err = policy.Check(nonGit, cat, now)
	if err != nil {
		t.Fatalf("Check nonGit dir: %v", err)
	}
	if res.Verdict != policy.VerdictBackupRequired || res.ExitCode != 10 {
		t.Fatalf("nonGit dir: got %s/%d, want BACKUP_REQUIRED/10", res.Verdict, res.ExitCode)
	}
	if len(res.Files) != 2 {
		t.Fatalf("nonGit dir: expected 2 file verdicts, got %d", len(res.Files))
	}
}

func TestSensitivityClassifier(t *testing.T) {
	dir := t.TempDir()

	// Filename pattern matches.
	filenameCases := []string{
		".env",
		".env.production",
		"id_rsa",
		"id_ed25519_work",
		"server.pem",
		"private.key",
		"cert.p12",
		"bundle.pfx",
		"prod.kubeconfig",
		".netrc",
		".npmrc",
		"service_secret.json",
		"aws_credentials.txt",
		"github_token.txt",
	}
	for _, name := range filenameCases {
		p := filepath.Join(dir, name)
		writeTestFile(t, p, []byte("non-empty placeholder text\n"))
		sens, reasons, err := policy.ClassifySensitivity(p)
		if err != nil {
			t.Fatalf("ClassifySensitivity(%s): %v", name, err)
		}
		if !sens || len(reasons) == 0 {
			t.Errorf("ClassifySensitivity(%s): got (%v, %v), want sensitive=true", name, sens, reasons)
		}
	}

	// Content scan matches (neutral filename).
	secretMarker := "ghp_1234567890abcdefghijklmnopqrstuvwx"
	contentCases := []struct {
		name    string
		content string
		secret  string
	}{
		{"pem.txt", "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA...\n-----END RSA PRIVATE KEY-----\n", "MIIEowIBAAKCAQEA"},
		{"gh.txt", "GITHUB_PAT=" + secretMarker + "\n", secretMarker},
		{"openai.txt", "key = sk-proj1234567890abcdef123456\n", "sk-proj1234567890abcdef123456"},
		{"aws.txt", "aws_access_key_id = AKIAIOSFODNN7EXAMPLE\n", "AKIAIOSFODNN7EXAMPLE"},
		{"kv.yaml", "db:\n  password: super_secret_password_99\n  api_key: xyz_real_api_key_value\n", "super_secret_password_99"},
	}
	for _, tc := range contentCases {
		p := filepath.Join(dir, tc.name)
		writeTestFile(t, p, []byte(tc.content))
		sens, reasons, err := policy.ClassifySensitivity(p)
		if err != nil {
			t.Fatalf("ClassifySensitivity(%s): %v", tc.name, err)
		}
		if !sens || len(reasons) == 0 {
			t.Errorf("ClassifySensitivity(%s): got (%v, %v), want sensitive=true", tc.name, sens, reasons)
		}
		for _, r := range reasons {
			if strings.Contains(r, tc.secret) {
				t.Errorf("reason %q leaked secret value %q", r, tc.secret)
			}
		}
	}

	// Binary file with NUL bytes should skip content scan.
	binFile := filepath.Join(dir, "data.bin")
	binData := append([]byte{0x00, 0x01, 0x02}, []byte("ghp_1234567890abcdefghijklmnopqrstuvwx")...)
	writeTestFile(t, binFile, binData)
	if sens, _, err := policy.ClassifySensitivity(binFile); err != nil || sens {
		t.Fatalf("binary file: got (%v, %v), want (false, nil)", sens, err)
	}

	// Secret past 64 KiB boundary should not trigger content scan.
	largeFile := filepath.Join(dir, "large.log")
	largeData := append(bytes.Repeat([]byte("a"), 65*1024), []byte("\npassword=secret_after_64kb\n")...)
	writeTestFile(t, largeFile, largeData)
	if sens, _, err := policy.ClassifySensitivity(largeFile); err != nil || sens {
		t.Fatalf("large file past 64KB: got (%v, %v), want (false, nil)", sens, err)
	}

	// Clean source & documentation files should return false.
	cleanCases := []struct {
		name    string
		content string
	}{
		{"main.go", "package main\nfunc main() {\n\t// password: example\n\tprintln(\"hello\")\n}\n"},
		{"config.example.yaml", "password: \"\"\napi_key: ${API_KEY}\n# secret: changeme\n"},
		{"schema.json", `{"password": "", "api_key": "changeme"}` + "\n"},
	}
	for _, tc := range cleanCases {
		p := filepath.Join(dir, tc.name)
		writeTestFile(t, p, []byte(tc.content))
		sens, reasons, err := policy.ClassifySensitivity(p)
		if err != nil {
			t.Fatalf("ClassifySensitivity(%s): %v", tc.name, err)
		}
		if sens {
			t.Errorf("clean file %s flagged sensitive with reasons=%v", tc.name, reasons)
		}
	}
}

func TestLegacyBackupMatcher(t *testing.T) {
	positive := []struct {
		input string
		orig  string
	}{
		{"Flower_SS_merged.yaml.bak.20261215", "Flower_SS_merged.yaml"},
		{"hooks.json.bak_20261203", "hooks.json"},
		{"nginx.conf.bak", "nginx.conf"},
		{"nginx.conf.bak-20261215", "nginx.conf"},
		{"settings.backup", "settings"},
		{"settings.backup.1", "settings"},
		{"settings.backup_old", "settings"},
		{"foo.orig", "foo"},
		{"bar.old", "bar"},
		{".agentrouter-headers-before-20261110.json", ".agentrouter-headers.json"},
		{"app_before_20261110.yaml", "app.yaml"},
		{"/tmp/dir/hooks.json.bak_20261203", "hooks.json"},
	}
	for _, tc := range positive {
		ok, orig := policy.IsLegacyBackupName(tc.input)
		if !ok || orig != tc.orig {
			t.Errorf("IsLegacyBackupName(%q) = (%v, %q), want (true, %q)", tc.input, ok, orig, tc.orig)
		}
	}

	negative := []string{
		"main.go",
		"backup.go",
		"bak_utils.go",
		"orig_config.json",
		"old_handler.py",
		"mybackup.txt",
		"foo.bakery",
		".env",
		"README.md",
	}
	for _, name := range negative {
		if ok, orig := policy.IsLegacyBackupName(name); ok {
			t.Errorf("IsLegacyBackupName(%q) = (true, %q), want (false, \"\")", name, orig)
		}
	}
}
