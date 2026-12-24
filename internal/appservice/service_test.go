package appservice

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/syncer"
)

func setupIsolatedEnv(t *testing.T) (string, *Service) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg-config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "xdg-data"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "xdg-cache"))

	svc := New(Options{DefaultScanDir: root})
	return root, svc
}

func TestVaultLifecycleSnapshotsAndDiffRestore(t *testing.T) {
	root, svc := setupIsolatedEnv(t)
	ctx := context.Background()

	ov0, err := svc.GetOverview(ctx)
	if err != nil {
		t.Fatalf("GetOverview uninitialized: %v", err)
	}
	if ov0.Initialized {
		t.Fatal("expected uninitialized vault initially")
	}

	ov, err := svc.InitVault(ctx, InitVaultRequest{Encrypt: true})
	if err != nil {
		t.Fatalf("InitVault: %v", err)
	}
	if !ov.Initialized || !ov.Encrypted {
		t.Fatalf("expected initialized encrypted vault, got initialized=%v encrypted=%v", ov.Initialized, ov.Encrypted)
	}

	// Create a sample file and run policy CheckPath.
	workDir := filepath.Join(root, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(workDir, "nginx.conf")
	if err := os.WriteFile(cfgFile, []byte("server { listen 80; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	chk, err := svc.CheckPath(ctx, cfgFile)
	if err != nil {
		t.Fatalf("CheckPath: %v", err)
	}
	if !chk.Exists || chk.IsDir || chk.Policy.Verdict == "" {
		t.Fatalf("unexpected CheckPath result: %+v", chk)
	}

	// Save snapshot.
	saved, err := svc.SaveSnapshot(ctx, SaveSnapshotRequest{
		Path:           cfgFile,
		Reason:         "before TLS migration",
		RetentionClass: "milestone",
		Tags:           []string{"nginx", "prod"},
	})
	if err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}
	if saved.Manifest == nil || saved.Manifest.SnapshotID == "" {
		t.Fatalf("expected saved manifest, got %+v", saved)
	}
	snapID := saved.Manifest.SnapshotID

	// List & Get.
	listResp, err := svc.ListSnapshots(ctx, ListSnapshotsRequest{Query: "TLS"})
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	if listResp.Count != 1 || listResp.Snapshots[0].SnapshotID != snapID {
		t.Fatalf("unexpected ListSnapshots result: %+v", listResp)
	}

	detail, err := svc.GetSnapshot(ctx, snapID)
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if !detail.HasLocalBlobs || detail.Manifest.Reason != "before TLS migration" {
		t.Fatalf("unexpected GetSnapshot detail: %+v", detail)
	}

	// Modify file on disk -> Diff -> Restore (dry-run then real).
	if err := os.WriteFile(cfgFile, []byte("server { listen 443 ssl; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diffRes, err := svc.DiffSnapshot(ctx, snapID, "")
	if err != nil {
		t.Fatalf("DiffSnapshot: %v", err)
	}
	if !diffRes.HasChanges {
		t.Fatalf("expected diff changes after editing disk file, got %+v", diffRes)
	}

	dryRes, err := svc.RestoreSnapshot(ctx, RestoreSnapshotRequest{
		SnapshotID: snapID,
		DryRun:     true,
	})
	if err != nil {
		t.Fatalf("RestoreSnapshot dry-run: %v", err)
	}
	if !dryRes.DryRun {
		t.Fatal("expected dry_run=true")
	}

	realRes, err := svc.RestoreSnapshot(ctx, RestoreSnapshotRequest{
		SnapshotID: snapID,
		DryRun:     false,
	})
	if err != nil {
		t.Fatalf("RestoreSnapshot real: %v", err)
	}
	if realRes.SafetySnapshotID == "" {
		t.Fatal("expected safety snapshot to be created on restore")
	}
	restoredBytes, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(restoredBytes) != "server { listen 80; }\n" {
		t.Fatalf("unexpected restored file content: %q", string(restoredBytes))
	}

	// Delete snapshot.
	if err := svc.DeleteSnapshot(ctx, snapID); err != nil {
		t.Fatalf("DeleteSnapshot: %v", err)
	}
	if _, err := svc.GetSnapshot(ctx, snapID); err == nil {
		t.Fatal("expected GetSnapshot to fail after DeleteSnapshot")
	}
}

func TestConnectorsCRUDTestSyncAndSecretFiles(t *testing.T) {
	root, svc := setupIsolatedEnv(t)
	ctx := context.Background()

	if _, err := svc.InitVault(ctx, InitVaultRequest{Encrypt: true}); err != nil {
		t.Fatalf("InitVault: %v", err)
	}

	catalog := svc.ListConnectorCatalog()
	if len(catalog) != 12 {
		t.Fatalf("expected 12 connector types in catalog, got %d", len(catalog))
	}

	// Create a file and snapshot so sync has work to push.
	sampleFile := filepath.Join(root, "app.yaml")
	if err := os.WriteFile(sampleFile, []byte("port: 8080\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveSnapshot(ctx, SaveSnapshotRequest{
		Path:   sampleFile,
		Reason: "sync test",
	}); err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}

	// Test a draft local connector before saving.
	remoteDir := filepath.Join(root, "aio-remote")
	if err := os.MkdirAll(remoteDir, 0o700); err != nil {
		t.Fatal(err)
	}
	draftTest, err := svc.TestConnector(ctx, ConnectorTestRequest{
		Draft: &ConnectorSaveRequest{
			Name:    "nas-backup",
			Type:    "local",
			Path:    remoteDir,
			Encrypt: true,
		},
	})
	if err != nil {
		t.Fatalf("TestConnector draft: %v", err)
	}
	if !draftTest.OK || !draftTest.Reachable || draftTest.RepoInitialized {
		t.Fatalf("unexpected draft test result: %+v", draftTest)
	}

	// Save connector with InitRepo + AutoSync + inline secret (to verify 0600 secret persistence).
	saveResp, err := svc.SaveConnector(ctx, ConnectorSaveRequest{
		Name:           "nas-backup",
		Type:           "local",
		Path:           remoteDir,
		Encrypt:        true,
		AutoSync:       true,
		InitRepo:       true,
		InlineToken:    "super-secret-token-value",
		InlinePassword: "super-secret-password-value",
	})
	if err != nil {
		t.Fatalf("SaveConnector: %v", err)
	}
	if !saveResp.Initialized || saveResp.KeyID == "" {
		t.Fatalf("expected initialized connector with key_id, got %+v", saveResp)
	}
	if !saveResp.Connector.AutoSync || !saveResp.Connector.HasTokenFile || !saveResp.Connector.HasPasswordFile {
		t.Fatalf("expected auto_sync and secret files recorded, got %+v", saveResp.Connector)
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(saveResp.Connector.TokenFile); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("token file must have 0600 perms, err=%v mode=%v", err, st.Mode().Perm())
		}
		if st, err := os.Stat(saveResp.Connector.PasswordFile); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("password file must have 0600 perms, err=%v mode=%v", err, st.Mode().Perm())
		}
	}

	// Ensure inline secrets were NOT written into config.yaml.
	ov, err := svc.GetOverview(ctx)
	if err != nil {
		t.Fatalf("GetOverview: %v", err)
	}
	cfgBytes, err := os.ReadFile(ov.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cfgBytes), "super-secret-token-value") || strings.Contains(string(cfgBytes), "super-secret-password-value") {
		t.Fatal("config.yaml must never contain plaintext inline secrets")
	}

	// Test saved connector -> now RepoInitialized=true.
	savedTest, err := svc.TestConnector(ctx, ConnectorTestRequest{Name: "nas-backup"})
	if err != nil {
		t.Fatalf("TestConnector saved: %v", err)
	}
	if !savedTest.OK || !savedTest.RepoInitialized || !savedTest.Encrypted {
		t.Fatalf("unexpected saved test result: %+v", savedTest)
	}

	// Push sync.
	pushRes, err := svc.SyncConnector(ctx, SyncRequest{Remote: "nas-backup", Direction: "push"})
	if err != nil {
		t.Fatalf("SyncConnector push: %v", err)
	}
	if len(pushRes.Reports) != 1 || len(pushRes.Reports[0].ManifestsSynced) != 1 {
		t.Fatalf("unexpected push report: %+v", pushRes)
	}

	// Pull index sync.
	pullRes, err := svc.SyncConnector(ctx, SyncRequest{Remote: "nas-backup", Direction: "pull", PullIndex: true})
	if err != nil {
		t.Fatalf("SyncConnector pull: %v", err)
	}
	if len(pullRes.Reports) != 1 {
		t.Fatalf("unexpected pull report: %+v", pullRes)
	}

	// Rename connector and update defaults.
	renamed, err := svc.SaveConnector(ctx, ConnectorSaveRequest{
		OriginalName: "nas-backup",
		Name:         "aio-vault",
		Type:         "local",
		Path:         remoteDir,
		Encrypt:      true,
		AutoSync:     true,
	})
	if err != nil {
		t.Fatalf("SaveConnector rename: %v", err)
	}
	if renamed.Connector.Name != "aio-vault" || !renamed.Connector.AutoSync {
		t.Fatalf("unexpected renamed connector: %+v", renamed.Connector)
	}

	// UpdateDefaults.
	ov2, err := svc.UpdateDefaults(ctx, UpdateDefaultsRequest{
		RetentionClass:  "milestone",
		MaxFileSizeMB:   512,
		AutoSyncRemotes: []string{"aio-vault"},
	})
	if err != nil {
		t.Fatalf("UpdateDefaults: %v", err)
	}
	if ov2.DefaultRetentionClass != "milestone" || ov2.MaxFileSize != 512*1024*1024 || len(ov2.AutoSyncRemotes) != 1 {
		t.Fatalf("unexpected updated defaults: %+v", ov2)
	}

	// DeleteConnector.
	if err := svc.DeleteConnector(ctx, "aio-vault"); err != nil {
		t.Fatalf("DeleteConnector: %v", err)
	}
	conns, err := svc.ListConnectors(ctx)
	if err != nil {
		t.Fatalf("ListConnectors: %v", err)
	}
	if len(conns) != 0 {
		t.Fatalf("expected 0 connectors after delete, got %d", len(conns))
	}
}

func TestScanAndAdoptLegacy(t *testing.T) {
	root, svc := setupIsolatedEnv(t)
	ctx := context.Background()

	if _, err := svc.InitVault(ctx, InitVaultRequest{Encrypt: false}); err != nil {
		t.Fatalf("InitVault: %v", err)
	}

	legacyDir := filepath.Join(root, "legacy")
	if err := os.MkdirAll(legacyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	orig := filepath.Join(legacyDir, "config.yaml")
	bak := filepath.Join(legacyDir, "config.yaml.bak.20261201")
	if err := os.WriteFile(orig, []byte("v: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bak, []byte("v: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	scanRes, err := svc.ScanLegacy(ctx, legacyDir)
	if err != nil {
		t.Fatalf("ScanLegacy: %v", err)
	}
	if scanRes.Count != 1 || scanRes.Matches[0].Path != bak {
		t.Fatalf("unexpected ScanLegacy result: %+v", scanRes)
	}

	adoptRes, err := svc.AdoptLegacy(ctx, AdoptRequest{
		Paths:       []string{bak},
		Reason:      "clean scattered bak",
		PruneSource: true,
	})
	if err != nil {
		t.Fatalf("AdoptLegacy: %v", err)
	}
	if len(adoptRes.Items) != 1 || !adoptRes.Items[0].Pruned {
		t.Fatalf("unexpected AdoptLegacy result: %+v", adoptRes)
	}
	if _, err := os.Stat(bak); !os.IsNotExist(err) {
		t.Fatalf("expected adopted bak file to be pruned, stat err=%v", err)
	}
}

func TestDeleteSnapshotWithRemoteOption(t *testing.T) {
	root, svc := setupIsolatedEnv(t)
	ctx := context.Background()

	if _, err := svc.InitVault(ctx, InitVaultRequest{Encrypt: true}); err != nil {
		t.Fatalf("InitVault: %v", err)
	}

	remoteDir := filepath.Join(root, "cloud-remote")
	if err := os.MkdirAll(remoteDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveConnector(ctx, ConnectorSaveRequest{
		Name:     "mock-cloud",
		Type:     "local",
		Path:     remoteDir,
		Encrypt:  true,
		AutoSync: true,
		InitRepo: true,
	}); err != nil {
		t.Fatalf("SaveConnector: %v", err)
	}

	f1 := filepath.Join(root, "one.conf")
	f2 := filepath.Join(root, "two.conf")
	if err := os.WriteFile(f1, []byte("one=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("two=2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	s1, err := svc.SaveSnapshot(ctx, SaveSnapshotRequest{Path: f1, Reason: "local-only delete test", AutoSync: true})
	if err != nil {
		t.Fatalf("SaveSnapshot 1: %v", err)
	}
	s2, err := svc.SaveSnapshot(ctx, SaveSnapshotRequest{Path: f2, Reason: "remote delete test", AutoSync: true})
	if err != nil {
		t.Fatalf("SaveSnapshot 2: %v", err)
	}

	// 1. Free local space on synced snapshot s1 -> stays in catalog as cloud-only, reclaims disk,
	// and can STILL restore on demand from mock-cloud!
	offloadRes, err := svc.DeleteSnapshotWithOptions(ctx, DeleteSnapshotRequest{
		SnapshotID: s1.Manifest.SnapshotID,
		Mode:       "free_local",
	})
	if err != nil {
		t.Fatalf("DeleteSnapshotWithOptions(free_local): %v", err)
	}
	if !offloadRes.Offloaded || offloadRes.LocalDeleted || offloadRes.ReclaimedBytes <= 0 {
		t.Fatalf("unexpected offload result: %+v", offloadRes)
	}
	detailS1, err := svc.GetSnapshot(ctx, s1.Manifest.SnapshotID)
	if err != nil {
		t.Fatalf("expected s1 to remain searchable in catalog after free_local, err=%v", err)
	}
	if detailS1.HasLocalBlobs || len(detailS1.Remotes) != 1 || detailS1.Remotes[0] != "mock-cloud" {
		t.Fatalf("expected s1 to become cloud-only on mock-cloud, got %+v", detailS1)
	}
	restoreTarget := filepath.Join(root, "restored-from-cloud.conf")
	if _, err := svc.RestoreSnapshot(ctx, RestoreSnapshotRequest{
		SnapshotID:     s1.Manifest.SnapshotID,
		To:             restoreTarget,
		NoSafetyBackup: true,
	}); err != nil {
		t.Fatalf("RestoreSnapshot on-demand from cloud after free_local: %v", err)
	}
	if gotBytes, err := os.ReadFile(restoreTarget); err != nil || string(gotBytes) != "one=1\n" {
		t.Fatalf("unexpected restored cloud content: %q err=%v", string(gotBytes), err)
	}

	// 1b. Free local space on a local-only snapshot (no remote) must fail safely.
	localOnlyFile := filepath.Join(root, "local-only.conf")
	if err := os.WriteFile(localOnlyFile, []byte("local=only\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sLocalOnly, err := svc.SaveSnapshot(ctx, SaveSnapshotRequest{Path: localOnlyFile, Reason: "local only", AutoSync: false})
	if err != nil {
		t.Fatalf("SaveSnapshot local-only: %v", err)
	}
	if _, err := svc.DeleteSnapshotWithOptions(ctx, DeleteSnapshotRequest{
		SnapshotID: sLocalOnly.Manifest.SnapshotID,
		Mode:       "free_local",
	}); err == nil {
		t.Fatal("expected free_local to fail safely for local-only snapshot with no cloud copy")
	}

	// 2. Default delete (Mode: "delete") on s2 -> removes both local and remote manifest, reclaims local blobs,
	// and pull-index will NOT resurrect s2.
	res2, err := svc.DeleteSnapshotWithOptions(ctx, DeleteSnapshotRequest{
		SnapshotID: s2.Manifest.SnapshotID,
		Mode:       "delete",
	})
	if err != nil {
		t.Fatalf("DeleteSnapshotWithOptions(delete): %v", err)
	}
	if !res2.LocalDeleted || len(res2.RemotesDeleted) != 1 || res2.RemotesDeleted[0] != "mock-cloud" || res2.ReclaimedBytes <= 0 {
		t.Fatalf("unexpected remote delete result: %+v", res2)
	}

	// Run pull-index: s1 stays cloud-only, s2 stays permanently gone!
	if _, err := svc.SyncConnector(ctx, SyncRequest{Remote: "mock-cloud", Direction: "pull", PullIndex: true}); err != nil {
		t.Fatalf("SyncConnector pull-index: %v", err)
	}
	if _, err := svc.GetSnapshot(ctx, s1.Manifest.SnapshotID); err != nil {
		t.Fatalf("expected s1 to remain in catalog, err=%v", err)
	}
	if _, err := svc.GetSnapshot(ctx, s2.Manifest.SnapshotID); err == nil {
		t.Fatal("expected s2 to remain deleted after Mode=delete and pull-index")
	}

	// 3. Batch delete multiple snapshots (cloud-only s1 + local-only sLocalOnly + synced s3).
	f3 := filepath.Join(root, "three.conf")
	if err := os.WriteFile(f3, []byte("three=3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s3, err := svc.SaveSnapshot(ctx, SaveSnapshotRequest{Path: f3, Reason: "batch delete test", AutoSync: true})
	if err != nil {
		t.Fatalf("SaveSnapshot 3: %v", err)
	}

	batchRes, err := svc.DeleteSnapshotsBatch(ctx, DeleteSnapshotsBatchRequest{
		SnapshotIDs: []string{s1.Manifest.SnapshotID, sLocalOnly.Manifest.SnapshotID, s3.Manifest.SnapshotID, s3.Manifest.SnapshotID},
		Mode:        "delete",
	})
	if err != nil {
		t.Fatalf("DeleteSnapshotsBatch: %v", err)
	}
	if len(batchRes.DeletedIDs) != 3 || len(batchRes.Failed) != 0 {
		t.Fatalf("unexpected batch delete result: %+v", batchRes)
	}
	if len(batchRes.RemotesDeleted) != 1 || batchRes.RemotesDeleted[0] != "mock-cloud" {
		t.Fatalf("expected mock-cloud in RemotesDeleted, got %+v", batchRes.RemotesDeleted)
	}
	if _, err := svc.SyncConnector(ctx, SyncRequest{Remote: "mock-cloud", Direction: "pull", PullIndex: true}); err != nil {
		t.Fatalf("SyncConnector pull-index after batch delete: %v", err)
	}
	listRes, err := svc.ListSnapshots(ctx, ListSnapshotsRequest{Limit: 50})
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	if listRes.Count != 0 {
		t.Fatalf("expected 0 snapshots after batch delete + pull-index, got %d", listRes.Count)
	}
}

func TestListSnapshotsDoesNotBlockDuringSync(t *testing.T) {
	root, svc := setupIsolatedEnv(t)
	ctx := context.Background()

	if _, err := svc.InitVault(ctx, InitVaultRequest{Encrypt: true}); err != nil {
		t.Fatalf("InitVault: %v", err)
	}
	sample := filepath.Join(root, "app.yaml")
	if err := os.WriteFile(sample, []byte("port: 8080\n"), 0o644); err != nil {
		t.Fatalf("write sample: %v", err)
	}
	saved, err := svc.SaveSnapshot(ctx, SaveSnapshotRequest{
		Path:   sample,
		Reason: "before edit",
	})
	if err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}
	snapID := saved.Manifest.SnapshotID

	// Simulate an active long-running SyncConnector holding syncMu and reporting progress.
	svc.syncMu.Lock()
	svc.setSyncProgress(&syncer.ProgressSnapshot{
		Remote:      "google-drive",
		Direction:   "push",
		Concurrency: syncer.DefaultPushConcurrency,
		Total:       1,
		Items: map[string]syncer.ItemProgress{
			snapID: {
				SnapshotID: snapID,
				Name:       "app.yaml",
				Status:     "uploading",
				Progress:   0.5,
			},
		},
	})
	defer func() {
		svc.setSyncProgress(nil)
		svc.syncMu.Unlock()
	}()

	done := make(chan error, 1)
	go func() {
		res, listErr := svc.ListSnapshots(ctx, ListSnapshotsRequest{Limit: 20})
		if listErr != nil {
			done <- listErr
			return
		}
		if res.Count != 1 {
			t.Errorf("expected 1 snapshot, got %d", res.Count)
		}
		done <- nil
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ListSnapshots during sync: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ListSnapshots blocked while syncMu was held")
	}

	st, err := svc.GetDaemonStatus(ctx)
	if err != nil {
		t.Fatalf("GetDaemonStatus: %v", err)
	}
	if !st.Syncing || st.Progress == nil || st.Progress.Remote != "google-drive" || st.Progress.Total != 1 {
		t.Fatalf("expected in-process sync progress in GetDaemonStatus, got %+v", st)
	}
}

func TestSaveSnapshotDirectToRemoteOfflineSpoolAndSensitiveGuard(t *testing.T) {
	root, svc := setupIsolatedEnv(t)
	ctx := context.Background()

	if _, err := svc.InitVault(ctx, InitVaultRequest{Encrypt: true}); err != nil {
		t.Fatalf("InitVault: %v", err)
	}

	// Register an encrypted remote whose backend cannot open (missing rclone remote / invalid path)
	// and an unencrypted remote to verify the sensitive-plaintext guard stays strict.
	if _, err := svc.SaveConnector(ctx, ConnectorSaveRequest{
		Name:         "offline-cloud",
		Type:         "sftp",
		Host:         "127.0.0.1",
		Port:         1,
		User:         "nobody",
		Path:         "/nonexistent",
		Encrypt:      true,
		InitRepo:     false,
	}); err != nil {
		t.Fatalf("SaveConnector offline-cloud: %v", err)
	}
	if _, err := svc.SaveConnector(ctx, ConnectorSaveRequest{
		Name:     "unenc-cloud",
		Type:     "webdav",
		Endpoint: "http://127.0.0.1:1/dav",
		Encrypt:  false,
		InitRepo: false,
	}); err != nil {
		t.Fatalf("SaveConnector unenc-cloud: %v", err)
	}

	workDir := filepath.Join(root, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	normalFile := filepath.Join(workDir, "notes.txt")
	if err := os.WriteFile(normalFile, []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(workDir, ".env")
	if err := os.WriteFile(envFile, []byte("SECRET_TOKEN=ghp_1234567890abcdefghijklmnopqrstuvwx\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Direct-to-remote encrypted target unreachable -> spools locally with warning.
	if _, err := svc.SetDefaultRouting(ctx, DefaultRoutingRequest{
		PrimaryTarget: "offline-cloud",
		KeepLocalCopy: false,
	}); err != nil {
		t.Fatalf("SetDefaultRouting offline-cloud: %v", err)
	}
	saved, err := svc.SaveSnapshot(ctx, SaveSnapshotRequest{
		Path:   normalFile,
		Reason: "offline spool test",
	})
	if err != nil {
		t.Fatalf("SaveSnapshot offline fallback returned error: %v", err)
	}
	if saved.Manifest == nil || !strings.Contains(saved.SyncWarning, "spooled locally") {
		t.Fatalf("expected local spool warning, got %+v", saved)
	}
	detail, err := svc.GetSnapshot(ctx, saved.Manifest.SnapshotID)
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if !detail.HasLocalBlobs || len(detail.Remotes) != 0 {
		t.Fatalf("expected spooled local-only snapshot, got has_local=%v remotes=%v", detail.HasLocalBlobs, detail.Remotes)
	}

	// 2. Direct-to-remote sensitive file to unencrypted target -> MUST remain hard error (never spool).
	if _, err := svc.SetDefaultRouting(ctx, DefaultRoutingRequest{
		PrimaryTarget: "unenc-cloud",
		KeepLocalCopy: false,
	}); err != nil {
		t.Fatalf("SetDefaultRouting unenc-cloud: %v", err)
	}
	if _, err := svc.SaveSnapshot(ctx, SaveSnapshotRequest{
		Path:   envFile,
		Reason: "sensitive guard test",
	}); !strings.Contains(errString(err), syncer.ErrSensitivePlaintextBlocked.Error()) {
		t.Fatalf("expected ErrSensitivePlaintextBlocked, got %v", err)
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
