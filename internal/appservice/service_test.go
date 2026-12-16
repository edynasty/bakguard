package appservice

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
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
