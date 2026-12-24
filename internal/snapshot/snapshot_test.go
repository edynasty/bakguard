package snapshot_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/policy"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/icloud"
	"github.com/edynasty/bakguard/internal/store/local"
)

func newTestEngine(t *testing.T) (*snapshot.Engine, *cas.Repo, *catalog.Catalog, store.Store) {
	t.Helper()
	ctx := context.Background()
	st, err := local.New("local-vault", "local", t.TempDir())
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	repo, err := cas.InitRepo(ctx, st, cas.InitOptions{Encrypt: false})
	if err != nil {
		t.Fatalf("cas.InitRepo: %v", err)
	}
	cat, err := catalog.Open(filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatalf("catalog.Open: %v", err)
	}
	t.Cleanup(func() { _ = cat.Close() })

	eng := &snapshot.Engine{
		Repo:    repo,
		Catalog: cat,
		HostID:  "test-host",
	}
	return eng, repo, cat, st
}

func writeFile(t *testing.T, path string, content []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, content, mode); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, string(out))
	}
}

func TestSaveDirectoryExcludesAndKeepsDotEnv(t *testing.T) {
	ctx := context.Background()
	eng, _, cat, _ := newTestEngine(t)

	projDir := t.TempDir()
	runGit(t, projDir, "init")
	runGit(t, projDir, "config", "user.email", "test@example.com")
	runGit(t, projDir, "config", "user.name", "Tester")

	writeFile(t, filepath.Join(projDir, ".gitignore"), []byte(".env\n"), 0o644)
	writeFile(t, filepath.Join(projDir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644)
	writeFile(t, filepath.Join(projDir, ".env"), []byte("API_KEY=super_real_secret_token_999\n"), 0o600)
	writeFile(t, filepath.Join(projDir, "node_modules", "pkg", "index.js"), []byte("module.exports = 1;\n"), 0o644)
	writeFile(t, filepath.Join(projDir, "dist", "app.bin"), []byte("compiled\n"), 0o644)
	writeFile(t, filepath.Join(projDir, "vendor", "v.go"), []byte("package v\n"), 0o644)
	writeFile(t, filepath.Join(projDir, ".venv", "pyvenv.cfg"), []byte("home = /usr\n"), 0o644)
	writeFile(t, filepath.Join(projDir, "target", "debug.out"), []byte("rust\n"), 0o644)

	runGit(t, projDir, "add", ".gitignore", "main.go")
	runGit(t, projDir, "commit", "-m", "init")

	// Symlink inside directory (pointing outside root) must be stored as symlink entry without dereferencing.
	outsideTarget := filepath.Join(t.TempDir(), "outside-secret.txt")
	writeFile(t, outsideTarget, []byte("DO_NOT_READ_DEREF_SECRET\n"), 0o600)
	linkPath := filepath.Join(projDir, "ext-link")
	if err := os.Symlink(outsideTarget, linkPath); err != nil {
		t.Fatalf("os.Symlink: %v", err)
	}

	m, err := eng.Save(ctx, snapshot.SaveOptions{
		Path:           projDir,
		Reason:         "save project with .env and symlink",
		Actor:          "agent:antigravity",
		SessionID:      "sess-7",
		RetentionClass: cas.RetentionWorking,
		Tags:           []string{"proj", "env"},
	})
	if err != nil {
		t.Fatalf("Save dir: %v", err)
	}

	if m.SourceType != "dir" {
		t.Fatalf("SourceType = %q, want dir", m.SourceType)
	}
	if m.Origin != "agent" {
		t.Fatalf("Origin = %q, want agent", m.Origin)
	}
	if !m.Sensitive || len(m.SensitivityReasons) == 0 {
		t.Fatalf("expected Sensitive=true due to .env, got sensitive=%v reasons=%v", m.Sensitive, m.SensitivityReasons)
	}
	if !m.Git.IsRepo || m.Git.Branch == "" || m.Git.Commit == "" {
		t.Fatalf("expected populated GitMeta, got %+v", m.Git)
	}

	var gotPaths []string
	var sawEnv, sawLink bool
	for _, e := range m.Entries {
		gotPaths = append(gotPaths, e.RelPath)
		if e.RelPath == ".env" {
			sawEnv = true
			if !e.Sensitive {
				t.Fatalf(".env entry Sensitive = false, want true")
			}
		}
		if e.RelPath == "ext-link" {
			sawLink = true
			if !e.IsSymlink || e.SymlinkTarget != outsideTarget || e.SHA256 != "" {
				t.Fatalf("symlink entry unexpected: %+v", e)
			}
		}
		for _, ex := range policy.DefaultExcludes {
			if e.RelPath == ex || strings.HasPrefix(e.RelPath, ex+"/") {
				t.Fatalf("excluded path %q should not be in manifest entries", e.RelPath)
			}
		}
	}
	if !sawEnv || !sawLink {
		t.Fatalf("missing expected entries (sawEnv=%v, sawLink=%v): %v", sawEnv, sawLink, gotPaths)
	}

	// policy.Check on the directory immediately returns ALREADY_BACKED_UP.
	checkRes, err := policy.Check(projDir, cat, time.Now().UTC())
	if err != nil {
		t.Fatalf("policy.Check after Save: %v", err)
	}
	if checkRes.Verdict != policy.VerdictAlreadyBackedUp || checkRes.ExistingSnapshotID != m.SnapshotID {
		t.Fatalf("policy.Check after Save = (%s, %q), want (ALREADY_BACKED_UP, %q)", checkRes.Verdict, checkRes.ExistingSnapshotID, m.SnapshotID)
	}

	// Single-file Save also matches policy.Check ALREADY_BACKED_UP.
	singleFile := filepath.Join(t.TempDir(), "single.yaml")
	writeFile(t, singleFile, []byte("key: value\n"), 0o600)
	sm, err := eng.Save(ctx, snapshot.SaveOptions{
		Path:   singleFile,
		Reason: "single file",
	})
	if err != nil {
		t.Fatalf("Save single file: %v", err)
	}
	singleCheck, err := policy.Check(singleFile, cat, time.Now().UTC())
	if err != nil {
		t.Fatalf("policy.Check single file: %v", err)
	}
	if singleCheck.Verdict != policy.VerdictAlreadyBackedUp || singleCheck.ExistingSnapshotID != sm.SnapshotID {
		t.Fatalf("single policy.Check = (%s, %q), want (ALREADY_BACKED_UP, %q)", singleCheck.Verdict, singleCheck.ExistingSnapshotID, sm.SnapshotID)
	}

	// Enforce MaxFileSize before reading/uploading huge files.
	bigFile := filepath.Join(t.TempDir(), "big.dat")
	writeFile(t, bigFile, bytes.Repeat([]byte("A"), 2048), 0o644)
	eng.MaxFileSize = 1024
	if _, err := eng.Save(ctx, snapshot.SaveOptions{Path: bigFile, Reason: "too big"}); !errors.Is(err, snapshot.ErrFileTooLarge) {
		t.Fatalf("Save exceeding MaxFileSize err = %v, want ErrFileTooLarge", err)
	}
}

func TestDiffAndRestoreOverlayVsMirror(t *testing.T) {
	ctx := context.Background()
	eng, _, cat, _ := newTestEngine(t)

	workDir := t.TempDir()
	runGit(t, workDir, "init")
	runGit(t, workDir, "config", "user.email", "test@example.com")
	runGit(t, workDir, "config", "user.name", "Tester")

	fileA := filepath.Join(workDir, "config.yaml")
	fileB := filepath.Join(workDir, "sub", "data.bin")
	fileC := filepath.Join(workDir, "deleted_later.txt")
	writeFile(t, fileA, []byte("line1\nline2\nline3\n"), 0o640)
	writeFile(t, fileB, []byte{0x00, 0x01, 0x02, 0xff}, 0o600)
	writeFile(t, fileC, []byte("keep me in snapshot\n"), 0o644)

	saved, err := eng.Save(ctx, snapshot.SaveOptions{
		Path:   workDir,
		Reason: "baseline state",
		Actor:  "human:tester",
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Modify fileA, replace fileB binary, delete fileC, and add extra.txt on disk.
	writeFile(t, fileA, []byte("line1\nline2-edited\nline3\n"), 0o640)
	writeFile(t, fileB, []byte{0x00, 0x09, 0x08}, 0o600)
	if err := os.Remove(fileC); err != nil {
		t.Fatalf("remove fileC: %v", err)
	}
	extraFile := filepath.Join(workDir, "extra.txt")
	writeFile(t, extraFile, []byte("newer unrelated file\n"), 0o644)

	// Diff against default SourcePath.
	diffRes, err := eng.Diff(ctx, saved.SnapshotID, "")
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !diffRes.HasChanges {
		t.Fatal("Diff HasChanges = false, want true")
	}
	byRel := make(map[string]snapshot.DiffEntry)
	for _, de := range diffRes.Entries {
		byRel[de.RelPath] = de
	}
	if de, ok := byRel["config.yaml"]; !ok || de.Status != snapshot.DiffModified || !strings.Contains(de.UnifiedDiff, "-line2") || !strings.Contains(de.UnifiedDiff, "+line2-edited") {
		t.Fatalf("config.yaml diff unexpected: %+v", de)
	}
	if de, ok := byRel["sub/data.bin"]; !ok || de.Status != snapshot.DiffModified || !de.Binary {
		t.Fatalf("sub/data.bin diff unexpected: %+v", de)
	}
	if de, ok := byRel["deleted_later.txt"]; !ok || de.Status != snapshot.DiffMissing {
		t.Fatalf("deleted_later.txt diff unexpected: %+v", de)
	}
	if de, ok := byRel["extra.txt"]; !ok || de.Status != snapshot.DiffExtra {
		t.Fatalf("extra.txt diff unexpected: %+v", de)
	}

	// 1. Overlay restore: creates pre-restore safety snapshot, restores A/B/C, keeps extra.txt.
	overlayRes, err := eng.Restore(ctx, snapshot.RestoreOptions{
		SnapshotID: saved.SnapshotID,
		Mirror:     false,
	})
	if err != nil {
		t.Fatalf("Restore overlay: %v", err)
	}
	if overlayRes.SafetySnapshotID == "" {
		t.Fatal("expected pre-restore safety snapshot ID")
	}
	safetyM, _, _, err := cat.GetSnapshot(overlayRes.SafetySnapshotID)
	if err != nil || !strings.Contains(safetyM.Reason, saved.SnapshotID) {
		t.Fatalf("safety snapshot unexpected: m=%+v err=%v", safetyM, err)
	}
	gotA, _ := os.ReadFile(fileA)
	if string(gotA) != "line1\nline2\nline3\n" {
		t.Fatalf("after overlay restore config.yaml = %q", string(gotA))
	}
	if _, err := os.Stat(fileC); err != nil {
		t.Fatalf("after overlay restore deleted_later.txt missing: %v", err)
	}
	if _, err := os.Stat(extraFile); err != nil {
		t.Fatalf("overlay restore deleted extra.txt: %v", err)
	}
	if _, err := os.Stat(filepath.Join(workDir, ".git")); err != nil {
		t.Fatalf("overlay restore removed .git: %v", err)
	}

	// 2. Mirror DryRun: previews extra.txt and empty extra directories without touching disk.
	emptyExtraDir := filepath.Join(workDir, "empty_extra")
	emptyNestedChild := filepath.Join(workDir, "empty_parent", "empty_child")
	emptyInsideKept := filepath.Join(workDir, "sub", "empty_inside_kept")
	for _, d := range []string{emptyExtraDir, emptyNestedChild, emptyInsideKept} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	dryMirror, err := eng.Restore(ctx, snapshot.RestoreOptions{
		SnapshotID: saved.SnapshotID,
		DryRun:     true,
		Mirror:     true,
	})
	if err != nil {
		t.Fatalf("Restore mirror DryRun: %v", err)
	}
	for _, wantDel := range []string{"extra.txt", "empty_extra", "empty_parent/empty_child", "empty_parent", "sub/empty_inside_kept"} {
		if !slices.Contains(dryMirror.DeletedFiles, wantDel) {
			t.Fatalf("mirror DryRun DeletedFiles = %v, want %q", dryMirror.DeletedFiles, wantDel)
		}
	}
	if dryMirror.SafetySnapshotID != "" {
		t.Fatalf("DryRun created safety snapshot %q", dryMirror.SafetySnapshotID)
	}
	if _, err := os.Stat(extraFile); err != nil {
		t.Fatalf("DryRun actually deleted extra.txt: %v", err)
	}
	if _, err := os.Stat(emptyExtraDir); err != nil {
		t.Fatalf("DryRun actually deleted empty_extra: %v", err)
	}

	// 3. Mirror actual restore: deletes extra.txt and empty extra directories while preserving sub/ and .git!
	mirrorRes, err := eng.Restore(ctx, snapshot.RestoreOptions{
		SnapshotID:     saved.SnapshotID,
		Mirror:         true,
		NoSafetyBackup: true,
	})
	if err != nil {
		t.Fatalf("Restore mirror: %v", err)
	}
	for _, wantDel := range []string{"extra.txt", "empty_extra", "empty_parent/empty_child", "empty_parent", "sub/empty_inside_kept"} {
		if !slices.Contains(mirrorRes.DeletedFiles, wantDel) {
			t.Fatalf("mirror DeletedFiles = %v, want %q", mirrorRes.DeletedFiles, wantDel)
		}
	}
	if _, err := os.Stat(extraFile); !os.IsNotExist(err) {
		t.Fatalf("mirror restore did not delete extra.txt: stat err=%v", err)
	}
	for _, gone := range []string{emptyExtraDir, emptyNestedChild, filepath.Join(workDir, "empty_parent"), emptyInsideKept} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("mirror restore did not delete empty extra dir %q: stat err=%v", gone, err)
		}
	}
	if _, err := os.Stat(fileB); err != nil {
		t.Fatalf("mirror restore broke kept ancestor file sub/data.bin: %v", err)
	}
	if _, err := os.Stat(filepath.Join(workDir, ".git")); err != nil {
		t.Fatalf("mirror restore removed .git: %v", err)
	}
}

func TestRestoreRejectsTraversalAndEscapingSymlink(t *testing.T) {
	ctx := context.Background()
	eng, repo, cat, _ := newTestEngine(t)

	now := time.Now().UTC()
	payload := []byte("evil-content")
	shaHex, _, err := repo.PutBlob(ctx, bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}

	putMaliciousManifest := func(id string, entries []cas.Entry) {
		m := &cas.ManifestV1{
			SchemaVersion:  cas.SchemaVersion,
			SnapshotID:     id,
			CreatedAt:      now,
			HostID:         eng.HostID,
			SourcePath:     filepath.Join(t.TempDir(), "src"),
			SourceType:     "dir",
			RetentionClass: cas.RetentionWorking,
			ContentHash:    policy.HashEntries(entries),
			FileCount:      len(entries),
			Entries:        entries,
		}
		if err := repo.PutManifest(ctx, m); err != nil {
			t.Fatalf("PutManifest %s: %v", id, err)
		}
		if err := cat.UpsertSnapshot(m, true); err != nil {
			t.Fatalf("UpsertSnapshot %s: %v", id, err)
		}
	}

	// Case 1: rel_path traversal ("../evil") must be rejected BEFORE any writes.
	putMaliciousManifest("01MALICIOUSRELPATH00000001", []cas.Entry{
		{RelPath: "ok.txt", Mode: 0o644, ModTime: now, Size: int64(len(payload)), SHA256: shaHex},
		{RelPath: "../evil", Mode: 0o644, ModTime: now, Size: int64(len(payload)), SHA256: shaHex},
	})
	destParent := t.TempDir()
	dest1 := filepath.Join(destParent, "target1")
	if _, err := eng.Restore(ctx, snapshot.RestoreOptions{SnapshotID: "01MALICIOUSRELPATH00000001", To: dest1, NoSafetyBackup: true}); err == nil {
		t.Fatal("Restore with ../evil rel_path succeeded, want error")
	}
	if _, err := os.Stat(filepath.Join(destParent, "evil")); !os.IsNotExist(err) {
		t.Fatalf("traversal file was created outside restore root")
	}
	if _, err := os.Stat(filepath.Join(dest1, "ok.txt")); !os.IsNotExist(err) {
		t.Fatalf("partial file ok.txt was written before path validation rejected manifest")
	}

	// Case 2: absolute symlink target -> "/etc/passwd" must be rejected before any writes.
	putMaliciousManifest("01MALICIOUSABSSYM000000002", []cas.Entry{
		{RelPath: "ok.txt", Mode: 0o644, ModTime: now, Size: int64(len(payload)), SHA256: shaHex},
		{RelPath: "badlink", Mode: 0o777, ModTime: now, IsSymlink: true, SymlinkTarget: "/etc/passwd"},
	})
	dest2 := filepath.Join(t.TempDir(), "target2")
	if _, err := eng.Restore(ctx, snapshot.RestoreOptions{SnapshotID: "01MALICIOUSABSSYM000000002", To: dest2, NoSafetyBackup: true}); err == nil {
		t.Fatal("Restore with symlink -> /etc/passwd succeeded, want error")
	}
	if _, err := os.Stat(dest2); !os.IsNotExist(err) {
		t.Fatalf("dest2 was created despite invalid absolute symlink")
	}

	// Case 3: escaping relative symlink target -> "../../escape" must be rejected before any writes.
	putMaliciousManifest("01MALICIOUSRELSYM000000003", []cas.Entry{
		{RelPath: "sub/ok.txt", Mode: 0o644, ModTime: now, Size: int64(len(payload)), SHA256: shaHex},
		{RelPath: "sub/esc", Mode: 0o777, ModTime: now, IsSymlink: true, SymlinkTarget: "../../escape"},
	})
	dest3 := filepath.Join(t.TempDir(), "target3")
	if _, err := eng.Restore(ctx, snapshot.RestoreOptions{SnapshotID: "01MALICIOUSRELSYM000000003", To: dest3, NoSafetyBackup: true}); err == nil {
		t.Fatal("Restore with symlink -> ../../escape succeeded, want error")
	}
	if _, err := os.Stat(dest3); !os.IsNotExist(err) {
		t.Fatalf("dest3 was created despite escaping relative symlink")
	}

	// Case 4: valid in-root relative symlink ("sub/goodlink" -> "../ok.txt") succeeds.
	putMaliciousManifest("01VALIDRELSYM0000000000004", []cas.Entry{
		{RelPath: "ok.txt", Mode: 0o644, ModTime: now, Size: int64(len(payload)), SHA256: shaHex},
		{RelPath: "sub/goodlink", Mode: 0o777, ModTime: now, IsSymlink: true, SymlinkTarget: "../ok.txt"},
	})
	dest4 := filepath.Join(t.TempDir(), "target4")
	if _, err := eng.Restore(ctx, snapshot.RestoreOptions{SnapshotID: "01VALIDRELSYM0000000000004", To: dest4, NoSafetyBackup: true}); err != nil {
		t.Fatalf("Restore with valid in-root symlink failed: %v", err)
	}
	gotTarget, err := os.Readlink(filepath.Join(dest4, "sub", "goodlink"))
	if err != nil || gotTarget != "../ok.txt" {
		t.Fatalf("restored symlink target = (%q, %v), want ../ok.txt", gotTarget, err)
	}

	// Case 5: pre-existing symlink inside destination dir must not be traversed on restore.
	outsideDir := t.TempDir()
	dest5 := t.TempDir()
	if err := os.Symlink(outsideDir, filepath.Join(dest5, "sub")); err != nil {
		t.Fatalf("os.Symlink dest5/sub: %v", err)
	}
	putMaliciousManifest("01PREEXISTSYMLINK000000005", []cas.Entry{
		{RelPath: "sub/pwn.txt", Mode: 0o644, ModTime: now, Size: int64(len(payload)), SHA256: shaHex},
	})
	if _, err := eng.Restore(ctx, snapshot.RestoreOptions{SnapshotID: "01PREEXISTSYMLINK000000005", To: dest5, NoSafetyBackup: true}); err == nil {
		t.Fatal("Restore through pre-existing symlink inside dest succeeded, want error")
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "pwn.txt")); !os.IsNotExist(err) {
		t.Fatalf("pwn.txt written outside dest5 through pre-existing symlink")
	}

	// Case 6: chained manifest symlinks ("sub/hop" -> "..", "sub/esc" -> "hop/../../etc/passwd")
	// must be rejected BEFORE any writes.
	putMaliciousManifest("01CHAINEDSYMLINK0000000006", []cas.Entry{
		{RelPath: "ok.txt", Mode: 0o644, ModTime: now, Size: int64(len(payload)), SHA256: shaHex},
		{RelPath: "sub/hop", Mode: 0o777, ModTime: now, IsSymlink: true, SymlinkTarget: ".."},
		{RelPath: "sub/esc", Mode: 0o777, ModTime: now, IsSymlink: true, SymlinkTarget: "hop/../../etc/passwd"},
	})
	dest6 := filepath.Join(t.TempDir(), "target6")
	if _, err := eng.Restore(ctx, snapshot.RestoreOptions{SnapshotID: "01CHAINEDSYMLINK0000000006", To: dest6, NoSafetyBackup: true}); err == nil {
		t.Fatal("Restore with chained escaping symlink succeeded, want error")
	}
	if _, err := os.Stat(dest6); !os.IsNotExist(err) {
		t.Fatalf("dest6 was created despite chained escaping symlink")
	}

	// Case 7: manifest symlink loop must be rejected cleanly.
	putMaliciousManifest("01SYMLINKLOOP0000000000007", []cas.Entry{
		{RelPath: "a", Mode: 0o777, ModTime: now, IsSymlink: true, SymlinkTarget: "b"},
		{RelPath: "b", Mode: 0o777, ModTime: now, IsSymlink: true, SymlinkTarget: "a"},
	})
	dest7 := filepath.Join(t.TempDir(), "target7")
	if _, err := eng.Restore(ctx, snapshot.RestoreOptions{SnapshotID: "01SYMLINKLOOP0000000000007", To: dest7, NoSafetyBackup: true}); err == nil {
		t.Fatal("Restore with symlink loop succeeded, want error")
	}

	// Case 8: pre-existing sibling symlink on disk inside absDest referenced by manifest symlink target.
	dest8 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dest8, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir dest8/sub: %v", err)
	}
	if err := os.Symlink("..", filepath.Join(dest8, "sub", "hop")); err != nil {
		t.Fatalf("os.Symlink dest8/sub/hop: %v", err)
	}
	putMaliciousManifest("01SIBLINGSYMLINK0000000008", []cas.Entry{
		{RelPath: "ok.txt", Mode: 0o644, ModTime: now, Size: int64(len(payload)), SHA256: shaHex},
		{RelPath: "sub/esc", Mode: 0o777, ModTime: now, IsSymlink: true, SymlinkTarget: "hop/../../etc/passwd"},
	})
	if _, err := eng.Restore(ctx, snapshot.RestoreOptions{SnapshotID: "01SIBLINGSYMLINK0000000008", To: dest8, NoSafetyBackup: true}); err == nil {
		t.Fatal("Restore traversing pre-existing sibling symlink succeeded, want error")
	}
	if _, err := os.Stat(filepath.Join(dest8, "ok.txt")); !os.IsNotExist(err) {
		t.Fatalf("ok.txt was written despite sibling symlink escape")
	}
}

func TestScanAndAdoptPruneSourceVerified(t *testing.T) {
	ctx := context.Background()
	eng, repo, cat, _ := newTestEngine(t)

	scanDir := t.TempDir()
	legacy1 := filepath.Join(scanDir, "Flower_SS_merged.yaml.bak.20261215")
	legacy2 := filepath.Join(scanDir, "nested", "hooks.json.bak_20261203")
	ignoredLegacy := filepath.Join(scanDir, "node_modules", "foo.orig")
	normalFile := filepath.Join(scanDir, "main.go")

	legacy1Bytes := []byte("secret_token: ghp_1234567890abcdefghijklmnopqrstuvwx\n")
	legacy2Bytes := []byte(`{"hooks": {}}` + "\n")
	writeFile(t, legacy1, legacy1Bytes, 0o600)
	writeFile(t, legacy2, legacy2Bytes, 0o644)
	writeFile(t, ignoredLegacy, []byte("ignored\n"), 0o644)
	writeFile(t, normalFile, []byte("package main\n"), 0o644)

	matches, err := eng.Scan(ctx, scanDir)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("Scan matches = %d, want 2: %+v", len(matches), matches)
	}
	byPath := make(map[string]snapshot.ScanMatch)
	for _, m := range matches {
		byPath[m.Path] = m
	}
	if m1, ok := byPath[legacy1]; !ok || m1.InferredSourcePath != filepath.Join(scanDir, "Flower_SS_merged.yaml") || !m1.Sensitive {
		t.Fatalf("legacy1 ScanMatch unexpected: %+v", m1)
	}
	if m2, ok := byPath[legacy2]; !ok || m2.InferredSourcePath != filepath.Join(scanDir, "nested", "hooks.json") {
		t.Fatalf("legacy2 ScanMatch unexpected: %+v", m2)
	}

	// Adopt without pruning keeps source files.
	resNoPrune, err := eng.Adopt(ctx, snapshot.AdoptOptions{
		Path:        legacy2,
		Reason:      "archive old hook backup",
		PruneSource: false,
	})
	if err != nil {
		t.Fatalf("Adopt without prune: %v", err)
	}
	if len(resNoPrune.Items) != 1 || resNoPrune.Items[0].Pruned || !resNoPrune.Items[0].Verified {
		t.Fatalf("Adopt no-prune result unexpected: %+v", resNoPrune)
	}
	if _, err := os.Stat(legacy2); err != nil {
		t.Fatalf("legacy2 deleted despite PruneSource=false: %v", err)
	}
	mNoPrune, _, _, err := cat.GetSnapshot(resNoPrune.Items[0].SnapshotID)
	if err != nil {
		t.Fatalf("GetSnapshot adopted: %v", err)
	}
	if mNoPrune.Origin != "adopted" || mNoPrune.SourcePath != filepath.Join(scanDir, "nested", "hooks.json") {
		t.Fatalf("adopted manifest unexpected: origin=%q source=%q", mNoPrune.Origin, mNoPrune.SourcePath)
	}
	if !strings.Contains(mNoPrune.Reason, legacy2) {
		t.Fatalf("adopted manifest reason %q does not mention legacy path %q", mNoPrune.Reason, legacy2)
	}

	// Adopt directory with PruneSource: true verifies read-back SHA-256 and deletes source files.
	resPrune, err := eng.Adopt(ctx, snapshot.AdoptOptions{
		Path:        scanDir,
		PruneSource: true,
		Tags:        []string{"cleanup"},
	})
	if err != nil {
		t.Fatalf("Adopt with PruneSource: %v", err)
	}
	if len(resPrune.Items) != 2 {
		t.Fatalf("Adopt dir items = %d, want 2", len(resPrune.Items))
	}
	for _, it := range resPrune.Items {
		if !it.Verified || !it.Pruned {
			t.Fatalf("adopted item should be verified and pruned: %+v", it)
		}
		if _, err := os.Stat(it.LegacyPath); !os.IsNotExist(err) {
			t.Fatalf("legacy source %q still exists after PruneSource=true", it.LegacyPath)
		}
	}
	if _, err := os.Stat(normalFile); err != nil {
		t.Fatalf("normal file main.go was touched by Adopt: %v", err)
	}

	// Verify blob bytes in CAS actually match original legacy1Bytes.
	sum := sha256.Sum256(legacy1Bytes)
	wantHex := hex.EncodeToString(sum[:])
	var gotBuf bytes.Buffer
	if err := repo.GetBlob(ctx, wantHex, &gotBuf); err != nil {
		t.Fatalf("GetBlob after Adopt: %v", err)
	}
	if !bytes.Equal(gotBuf.Bytes(), legacy1Bytes) {
		t.Fatal("adopted blob bytes mismatch")
	}

	// If CAS already holds a corrupted blob for that hash, Adopt(PruneSource: true) must NOT delete source!
	badLegacy := filepath.Join(scanDir, "corrupt_check.conf.bak")
	badBytes := []byte("important backup payload\n")
	writeFile(t, badLegacy, badBytes, 0o600)
	badSum := sha256.Sum256(badBytes)
	badHex := hex.EncodeToString(badSum[:])
	// Pre-seed bad blob under badHex in store (empty BKG1 encoded payload).
	emptyHex, _, err := repo.PutBlob(ctx, bytes.NewReader(nil), 0)
	if err != nil {
		t.Fatalf("PutBlob empty: %v", err)
	}
	emptyKey, _ := cas.BlobKey(emptyHex)
	badKey, _ := cas.BlobKey(badHex)
	rc, _ := repo.Store().Get(ctx, emptyKey)
	emptyEncoded, _ := io.ReadAll(rc)
	_ = rc.Close()
	if err := repo.Store().Put(ctx, badKey, bytes.NewReader(emptyEncoded), int64(len(emptyEncoded))); err != nil {
		t.Fatalf("corrupt pre-seed blob: %v", err)
	}
	if _, err := eng.Adopt(ctx, snapshot.AdoptOptions{Path: badLegacy, PruneSource: true}); err == nil {
		t.Fatal("Adopt with corrupted CAS blob succeeded, want verification error")
	}
	if _, err := os.Stat(badLegacy); err != nil {
		t.Fatalf("source %q was deleted despite CAS verification failure!", badLegacy)
	}

	// Directory Adopt skips legacy-named symlinks cleanly without aborting regular legacy backups.
	symDir := t.TempDir()
	goodLegacy := filepath.Join(symDir, "service.conf.bak")
	symLegacy := filepath.Join(symDir, "broken_or_valid.conf.bak")
	writeFile(t, goodLegacy, []byte("port=8080\n"), 0o644)
	if err := os.Symlink(goodLegacy, symLegacy); err != nil {
		t.Fatalf("os.Symlink symLegacy: %v", err)
	}
	symAdoptRes, err := eng.Adopt(ctx, snapshot.AdoptOptions{
		Path:        symDir,
		PruneSource: true,
	})
	if err != nil {
		t.Fatalf("Adopt dir containing legacy-named symlink failed: %v", err)
	}
	if len(symAdoptRes.Items) != 1 || symAdoptRes.Items[0].LegacyPath != goodLegacy || !symAdoptRes.Items[0].Pruned {
		t.Fatalf("symAdoptRes Items unexpected: %+v", symAdoptRes.Items)
	}
	if !slices.Contains(symAdoptRes.Skipped, symLegacy) {
		t.Fatalf("symAdoptRes Skipped = %v, want %q", symAdoptRes.Skipped, symLegacy)
	}
	if _, err := os.Lstat(symLegacy); err != nil {
		t.Fatalf("skipped symlink %q was touched/removed: %v", symLegacy, err)
	}
}

func TestVerifyPruneAndGCGraceWindow(t *testing.T) {
	ctx := context.Background()
	baseNow := time.Now().UTC().Truncate(time.Second)
	eng, repo, cat, st := newTestEngine(t)
	eng.Now = func() time.Time { return baseNow }

	// Save two files: one working (30d), one ephemeral (7d).
	workFile := filepath.Join(t.TempDir(), "keep.txt")
	ephFile := filepath.Join(t.TempDir(), "temp.txt")
	writeFile(t, workFile, []byte("keep-forever-working-content\n"), 0o644)
	writeFile(t, ephFile, []byte("ephemeral-content-to-prune\n"), 0o644)

	mKeep, err := eng.Save(ctx, snapshot.SaveOptions{
		Path:           workFile,
		Reason:         "keep",
		RetentionClass: cas.RetentionWorking,
	})
	if err != nil {
		t.Fatalf("Save keep: %v", err)
	}
	mEph, err := eng.Save(ctx, snapshot.SaveOptions{
		Path:           ephFile,
		Reason:         "ephemeral",
		RetentionClass: cas.RetentionEphemeral,
	})
	if err != nil {
		t.Fatalf("Save eph: %v", err)
	}

	// Verify healthy repository passes.
	vres, err := eng.Verify(ctx, "")
	if err != nil {
		t.Fatalf("Verify healthy: %v", err)
	}
	if vres.CheckedSnapshots != 2 || vres.FailedSnapshots != 0 {
		t.Fatalf("Verify healthy result unexpected: %+v", vres)
	}

	// Prune DryRun at +8 days previews mEph without deleting.
	future8d := baseNow.Add(8 * 24 * time.Hour)
	pruneDry, err := eng.Prune(ctx, snapshot.PruneOptions{Now: future8d, DryRun: true})
	if err != nil {
		t.Fatalf("Prune DryRun: %v", err)
	}
	if !slices.Equal(pruneDry.PrunedIDs, []string{mEph.SnapshotID}) {
		t.Fatalf("Prune DryRun IDs = %v, want [%s]", pruneDry.PrunedIDs, mEph.SnapshotID)
	}
	if _, _, _, err := cat.GetSnapshot(mEph.SnapshotID); err != nil {
		t.Fatalf("Prune DryRun deleted snapshot from catalog: %v", err)
	}

	// Prune actual at +8 days removes mEph, keeps mKeep.
	pruneRes, err := eng.Prune(ctx, snapshot.PruneOptions{Now: future8d})
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if !slices.Equal(pruneRes.PrunedIDs, []string{mEph.SnapshotID}) {
		t.Fatalf("Prune IDs = %v, want [%s]", pruneRes.PrunedIDs, mEph.SnapshotID)
	}
	if _, _, _, err := cat.GetSnapshot(mEph.SnapshotID); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("mEph still in catalog after Prune: err=%v", err)
	}
	if _, err := repo.GetManifest(ctx, mEph.HostID, mEph.SnapshotID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("mEph manifest still in repo after Prune: err=%v", err)
	}

	// GC immediately (within 1h grace window) must skip the orphan blob!
	orphanSHA := mEph.Entries[0].SHA256
	gcWithin, err := eng.GC(ctx, snapshot.GCOptions{GraceWindow: 1 * time.Hour})
	if err != nil {
		t.Fatalf("GC within grace: %v", err)
	}
	if len(gcWithin.DeletedBlobs) != 0 || !slices.Contains(gcWithin.SkippedGrace, orphanSHA) {
		t.Fatalf("GC within grace unexpected: %+v", gcWithin)
	}
	if ok, _ := repo.HasBlob(ctx, orphanSHA); !ok {
		t.Fatal("orphan blob deleted inside grace window")
	}

	// GC after grace window sweeps orphan blob, preserves live blob of mKeep.
	gcAfter, err := eng.GC(ctx, snapshot.GCOptions{
		GraceWindow: 1 * time.Hour,
		Now:         time.Now().UTC().Add(2 * time.Hour),
	})
	if err != nil {
		t.Fatalf("GC after grace: %v", err)
	}
	if !slices.Equal(gcAfter.DeletedBlobs, []string{orphanSHA}) {
		t.Fatalf("GC DeletedBlobs = %v, want [%s]", gcAfter.DeletedBlobs, orphanSHA)
	}
	if ok, _ := repo.HasBlob(ctx, orphanSHA); ok {
		t.Fatal("orphan blob still exists after GC")
	}
	if ok, _ := repo.HasBlob(ctx, mKeep.Entries[0].SHA256); !ok {
		t.Fatal("live blob was wrongly deleted by GC")
	}

	// Corrupt live blob -> Verify catches corruption!
	liveKey, _ := cas.BlobKey(mKeep.Entries[0].SHA256)
	if err := st.Put(ctx, liveKey, bytes.NewReader([]byte("corrupted-bkg1-bytes")), 20); err != nil {
		t.Fatalf("corrupt live blob: %v", err)
	}
	badVerify, err := eng.Verify(ctx, mKeep.SnapshotID)
	if err == nil || badVerify == nil || badVerify.FailedSnapshots != 1 || badVerify.Snapshots[0].OK {
		t.Fatalf("Verify on corrupt blob = (%+v, %v), want error and FailedSnapshots=1", badVerify, err)
	}

	// Desktop Sync store rejects GC without ForceSingleHost.
	icStore, err := icloud.New("icloud-sync", t.TempDir())
	if err != nil {
		t.Fatalf("icloud.New: %v", err)
	}
	icRepo, err := cas.InitRepo(ctx, icStore, cas.InitOptions{})
	if err != nil {
		t.Fatalf("InitRepo icloud: %v", err)
	}
	icEng := &snapshot.Engine{Repo: icRepo, HostID: "mac-1"}
	if _, err := icEng.GC(ctx, snapshot.GCOptions{}); !errors.Is(err, cas.ErrSyncDirGCBlocked) {
		t.Fatalf("icloud GC without ForceSingleHost err = %v, want ErrSyncDirGCBlocked", err)
	}

	// Passive remote ("mount") defaults to 24h GC grace window: skipped at +12h, swept at +25h.
	mntStore, err := local.New("nas-mount", "mount", t.TempDir())
	if err != nil {
		t.Fatalf("local.New mount: %v", err)
	}
	mntRepo, err := cas.InitRepo(ctx, mntStore, cas.InitOptions{})
	if err != nil {
		t.Fatalf("InitRepo mount: %v", err)
	}
	mntEng := &snapshot.Engine{Repo: mntRepo, HostID: "mac-1", Now: func() time.Time { return baseNow }}
	orphanMountFile := filepath.Join(t.TempDir(), "mount-orphan.txt")
	writeFile(t, orphanMountFile, []byte("orphan on mount\n"), 0o644)
	mMount, err := mntEng.Save(ctx, snapshot.SaveOptions{
		Path:           orphanMountFile,
		Reason:         "mount save",
		RetentionClass: cas.RetentionWorking,
	})
	if err != nil {
		t.Fatalf("mount Save: %v", err)
	}
	// Prune using per-tier RetentionOverrides (12h for working).
	pruneOverride, err := mntEng.Prune(ctx, snapshot.PruneOptions{
		Now: baseNow.Add(13 * time.Hour),
		RetentionOverrides: map[cas.RetentionClass]time.Duration{
			cas.RetentionWorking: 12 * time.Hour,
		},
	})
	if err != nil || !slices.Equal(pruneOverride.PrunedIDs, []string{mMount.SnapshotID}) {
		t.Fatalf("mount Prune with override = (%+v, %v), want [%s]", pruneOverride, err, mMount.SnapshotID)
	}
	gc12h, err := mntEng.GC(ctx, snapshot.GCOptions{Now: time.Now().UTC().Add(12 * time.Hour)})
	if err != nil || len(gc12h.DeletedBlobs) != 0 || !slices.Contains(gc12h.SkippedGrace, mMount.Entries[0].SHA256) {
		t.Fatalf("mount GC at 12h = (%+v, %v), want skipped within 24h default grace", gc12h, err)
	}
	gc25h, err := mntEng.GC(ctx, snapshot.GCOptions{Now: time.Now().UTC().Add(25 * time.Hour)})
	if err != nil || !slices.Equal(gc25h.DeletedBlobs, []string{mMount.Entries[0].SHA256}) {
		t.Fatalf("mount GC at 25h = (%+v, %v), want deleted orphan", gc25h, err)
	}

	// Authoritative repo manifest scan in GC: even if a manifest is absent from local Catalog,
	// GC reads Repo manifests directly and protects its blobs.
	otherHostFile := filepath.Join(t.TempDir(), "other-host.txt")
	writeFile(t, otherHostFile, []byte("from another host manifest\n"), 0o644)
	otherEng := &snapshot.Engine{Repo: mntRepo, HostID: "other-host", Now: func() time.Time { return baseNow }}
	mOther, err := otherEng.Save(ctx, snapshot.SaveOptions{Path: otherHostFile, Reason: "other host"})
	if err != nil {
		t.Fatalf("otherEng Save: %v", err)
	}
	gcWithOther, err := mntEng.GC(ctx, snapshot.GCOptions{Now: time.Now().UTC().Add(48 * time.Hour)})
	if err != nil || len(gcWithOther.DeletedBlobs) != 0 || gcWithOther.LiveBlobs != 1 {
		t.Fatalf("GC with other host manifest = (%+v, %v), want LiveBlobs=1 and DeletedBlobs=0", gcWithOther, err)
	}
	if ok, _ := mntRepo.HasBlob(ctx, mOther.Entries[0].SHA256); !ok {
		t.Fatal("GC deleted blob referenced by another host's manifest in Repo")
	}
}

type zeroModTimeTestStore struct {
	*local.Store
	listZeroModTime bool
	statOverride    func(ctx context.Context, key string) (store.ObjectInfo, error)
}

func (s *zeroModTimeTestStore) List(ctx context.Context, prefix string) ([]store.ObjectInfo, error) {
	items, err := s.Store.List(ctx, prefix)
	if err != nil {
		return nil, err
	}
	if s.listZeroModTime {
		for i := range items {
			items[i].ModTime = time.Time{}
		}
	}
	return items, nil
}

func (s *zeroModTimeTestStore) Stat(ctx context.Context, key string) (store.ObjectInfo, error) {
	if s.statOverride != nil {
		return s.statOverride(ctx, key)
	}
	return s.Store.Stat(ctx, key)
}

func TestGCZeroModTimeRespectsGraceAndStatFallback(t *testing.T) {
	ctx := context.Background()
	baseNow := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	seedOrphan := func(t *testing.T, statFn func(ctx context.Context, key string) (store.ObjectInfo, error)) (*snapshot.Engine, *cas.Repo, string) {
		t.Helper()
		inner, err := local.New("remote-zero-mtime", "mount", t.TempDir())
		if err != nil {
			t.Fatalf("local.New: %v", err)
		}
		st := &zeroModTimeTestStore{
			Store:           inner,
			listZeroModTime: true,
			statOverride:    statFn,
		}
		repo, err := cas.InitRepo(ctx, st, cas.InitOptions{Encrypt: false})
		if err != nil {
			t.Fatalf("InitRepo: %v", err)
		}
		eng := &snapshot.Engine{Repo: repo, HostID: "host-1", Now: func() time.Time { return baseNow }}

		src := filepath.Join(t.TempDir(), "orphan.txt")
		writeFile(t, src, []byte("orphan-payload-"+t.Name()), 0o644)
		m, err := eng.Save(ctx, snapshot.SaveOptions{
			Path:           src,
			Reason:         "will be pruned",
			RetentionClass: cas.RetentionEphemeral,
		})
		if err != nil {
			t.Fatalf("Save: %v", err)
		}
		if _, err := eng.Prune(ctx, snapshot.PruneOptions{SnapshotIDs: []string{m.SnapshotID}}); err != nil {
			t.Fatalf("Prune: %v", err)
		}
		return eng, repo, m.Entries[0].SHA256
	}

	t.Run("ListAndStatZeroModTimeProtectedUnlessExplicitZeroGrace", func(t *testing.T) {
		var eng *snapshot.Engine
		var repo *cas.Repo
		var innerStat func(context.Context, string) (store.ObjectInfo, error)
		eng, repo, orphanSHA := seedOrphan(t, nil)
		st := repo.Store().(*zeroModTimeTestStore)
		innerStat = st.Store.Stat
		st.statOverride = func(ctx context.Context, key string) (store.ObjectInfo, error) {
			info, err := innerStat(ctx, key)
			if err != nil {
				return info, err
			}
			if strings.HasPrefix(key, "blobs/") {
				info.ModTime = time.Time{}
			}
			return info, nil
		}

		// With grace > 0 (default or explicit), zero ModTime from both List and Stat must protect the blob.
		gcRes, err := eng.GC(ctx, snapshot.GCOptions{
			GraceWindow: 1 * time.Hour,
			Now:         baseNow.Add(48 * time.Hour),
		})
		if err != nil {
			t.Fatalf("GC(grace=1h): %v", err)
		}
		if len(gcRes.DeletedBlobs) != 0 || !slices.Contains(gcRes.SkippedGrace, orphanSHA) {
			t.Fatalf("GC(grace=1h) = %+v, want orphan %s in SkippedGrace and 0 DeletedBlobs", gcRes, orphanSHA)
		}
		if ok, _ := repo.HasBlob(ctx, orphanSHA); !ok {
			t.Fatal("orphan blob with zero ModTime was deleted while grace > 0")
		}

		// Explicit --grace 0 (GraceWindow < 0 -> grace == 0) deletes zero-ModTime blobs.
		gcZero, err := eng.GC(ctx, snapshot.GCOptions{
			GraceWindow: -1,
			Now:         baseNow,
		})
		if err != nil {
			t.Fatalf("GC(grace=0): %v", err)
		}
		if !slices.Equal(gcZero.DeletedBlobs, []string{orphanSHA}) {
			t.Fatalf("GC(grace=0) DeletedBlobs = %v, want [%s]", gcZero.DeletedBlobs, orphanSHA)
		}
		if ok, _ := repo.HasBlob(ctx, orphanSHA); ok {
			t.Fatal("orphan blob still exists after explicit zero grace GC")
		}
	})

	t.Run("ListZeroModTimeFallsBackToStatOldModTimeAndDeletes", func(t *testing.T) {
		eng, repo, orphanSHA := seedOrphan(t, nil)
		st := repo.Store().(*zeroModTimeTestStore)
		st.statOverride = func(ctx context.Context, key string) (store.ObjectInfo, error) {
			info, err := st.Store.Stat(ctx, key)
			if err != nil {
				return info, err
			}
			if strings.HasPrefix(key, "blobs/") {
				info.ModTime = baseNow.Add(-2 * time.Hour)
			}
			return info, nil
		}

		gcRes, err := eng.GC(ctx, snapshot.GCOptions{
			GraceWindow: 1 * time.Hour,
			Now:         baseNow,
		})
		if err != nil {
			t.Fatalf("GC with Stat fallback: %v", err)
		}
		if !slices.Equal(gcRes.DeletedBlobs, []string{orphanSHA}) {
			t.Fatalf("GC DeletedBlobs = %v, want [%s]", gcRes.DeletedBlobs, orphanSHA)
		}
		if ok, _ := repo.HasBlob(ctx, orphanSHA); ok {
			t.Fatal("orphan blob past grace via Stat fallback was not deleted")
		}
	})

	t.Run("ListZeroModTimeStatErrorProtectsBlob", func(t *testing.T) {
		eng, repo, orphanSHA := seedOrphan(t, nil)
		st := repo.Store().(*zeroModTimeTestStore)
		st.statOverride = func(ctx context.Context, key string) (store.ObjectInfo, error) {
			if strings.HasPrefix(key, "blobs/") {
				return store.ObjectInfo{}, errors.New("transient backend timeout")
			}
			return st.Store.Stat(ctx, key)
		}

		gcRes, err := eng.GC(ctx, snapshot.GCOptions{
			GraceWindow: 1 * time.Hour,
			Now:         baseNow.Add(48 * time.Hour),
		})
		if err != nil {
			t.Fatalf("GC on Stat error: %v", err)
		}
		if len(gcRes.DeletedBlobs) != 0 || !slices.Contains(gcRes.SkippedGrace, orphanSHA) {
			t.Fatalf("GC on Stat error = %+v, want SkippedGrace=[%s] and 0 DeletedBlobs", gcRes, orphanSHA)
		}
		// Restore normal stat to verify blob still exists on disk.
		st.statOverride = nil
		if ok, _ := repo.HasBlob(ctx, orphanSHA); !ok {
			t.Fatal("orphan blob was deleted despite Stat error")
		}
	})

	t.Run("ListZeroModTimeFallsBackToStatRecentModTimeProtects", func(t *testing.T) {
		eng, repo, orphanSHA := seedOrphan(t, nil)
		st := repo.Store().(*zeroModTimeTestStore)
		st.statOverride = func(ctx context.Context, key string) (store.ObjectInfo, error) {
			info, err := st.Store.Stat(ctx, key)
			if err != nil {
				return info, err
			}
			if strings.HasPrefix(key, "blobs/") {
				info.ModTime = baseNow.Add(-10 * time.Minute)
			}
			return info, nil
		}

		gcRes, err := eng.GC(ctx, snapshot.GCOptions{
			GraceWindow: 1 * time.Hour,
			Now:         baseNow,
		})
		if err != nil {
			t.Fatalf("GC with recent Stat fallback: %v", err)
		}
		if len(gcRes.DeletedBlobs) != 0 || !slices.Contains(gcRes.SkippedGrace, orphanSHA) {
			t.Fatalf("GC with recent Stat fallback = %+v, want SkippedGrace=[%s] and 0 DeletedBlobs", gcRes, orphanSHA)
		}
		if ok, _ := repo.HasBlob(ctx, orphanSHA); !ok {
			t.Fatal("orphan blob within grace via Stat fallback was deleted")
		}
	})
}

func TestDiffSnapshotsFileAndDir(t *testing.T) {
	ctx := context.Background()
	st, err := local.New("local", "local", t.TempDir())
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	repo, err := cas.InitRepo(ctx, st, cas.InitOptions{Encrypt: false})
	if err != nil {
		t.Fatalf("InitRepo: %v", err)
	}
	cat, err := catalog.Open(filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatalf("catalog.Open: %v", err)
	}
	defer func() { _ = cat.Close() }()
	eng := &snapshot.Engine{Repo: repo, Catalog: cat, HostID: "mac-diff"}

	dir := t.TempDir()
	f1 := filepath.Join(dir, "a.txt")
	f2 := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(f1, []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("removed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v1, err := eng.Save(ctx, snapshot.SaveOptions{Path: dir, Reason: "v1"})
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(f1, []byte("line1\nline2-updated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(f2)
	if err := os.WriteFile(filepath.Join(dir, "c.txt"), []byte("added\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v2, err := eng.Save(ctx, snapshot.SaveOptions{Path: dir, Reason: "v2"})
	if err != nil {
		t.Fatal(err)
	}

	res, err := eng.DiffSnapshots(ctx, v1.SnapshotID, v2.SnapshotID)
	if err != nil {
		t.Fatalf("DiffSnapshots: %v", err)
	}
	if !res.HasChanges || len(res.Entries) != 3 {
		t.Fatalf("unexpected DiffSnapshots result: %+v", res)
	}
	statuses := map[string]snapshot.DiffStatus{}
	for _, ent := range res.Entries {
		statuses[ent.RelPath] = ent.Status
		if ent.RelPath == "a.txt" && !strings.Contains(ent.UnifiedDiff, "+line2-updated") {
			t.Fatalf("expected unified diff for a.txt, got %q", ent.UnifiedDiff)
		}
	}
	if statuses["a.txt"] != snapshot.DiffModified || statuses["b.txt"] != snapshot.DiffMissing || statuses["c.txt"] != snapshot.DiffExtra {
		t.Fatalf("unexpected statuses: %+v", statuses)
	}
}
