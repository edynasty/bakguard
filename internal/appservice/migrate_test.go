package appservice

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestRelocateLocalVaultAndMigrateLocations(t *testing.T) {
	root, svc := setupIsolatedEnv(t)
	ctx := context.Background()

	if _, err := svc.InitVault(ctx, InitVaultRequest{Encrypt: true}); err != nil {
		t.Fatalf("InitVault: %v", err)
	}

	workFile := filepath.Join(root, "nginx.conf")
	if err := os.WriteFile(workFile, []byte("worker_processes auto;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveSnapshot(ctx, SaveSnapshotRequest{
		Path:           workFile,
		Reason:         "before agent edit",
		RetentionClass: "working",
	}); err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}

	// 1. Relocate local vault to a new folder and verify snapshot remains readable.
	newVaultDir := filepath.Join(root, "custom-agent-vault")
	reloc, err := svc.RelocateLocalVault(ctx, RelocateVaultRequest{
		NewPath:   newVaultDir,
		RemoveOld: true,
	})
	if err != nil {
		t.Fatalf("RelocateLocalVault: %v", err)
	}
	if reloc.NewPath != newVaultDir || reloc.FilesMoved == 0 || !reloc.OldRemoved {
		t.Fatalf("unexpected relocate response: %+v", reloc)
	}
	if _, err := os.Stat(reloc.OldPath); !os.IsNotExist(err) {
		t.Fatalf("expected old vault %q to be removed", reloc.OldPath)
	}
	ov, err := svc.GetOverview(ctx)
	if err != nil {
		t.Fatalf("GetOverview after relocate: %v", err)
	}
	if ov.VaultPath != newVaultDir || !ov.Initialized || ov.Stats.SnapshotCount != 1 {
		t.Fatalf("overview mismatch after relocate: %+v", ov)
	}

	// 2. Register two storage locations (remote-a and remote-b) and migrate local -> remote-a -> remote-b.
	remADir := filepath.Join(root, "remote-a")
	remBDir := filepath.Join(root, "remote-b")
	if _, err := svc.SaveConnector(ctx, ConnectorSaveRequest{
		Name:      "remote-a",
		Type:      "local",
		Path:      remADir,
		Encrypt:   true,
		AutoSync:  true,
		InitRepo:  true,
	}); err != nil {
		t.Fatalf("SaveConnector remote-a: %v", err)
	}
	if _, err := svc.SaveConnector(ctx, ConnectorSaveRequest{
		Name:      "remote-b",
		Type:      "local",
		Path:      remBDir,
		Encrypt:   true,
		AutoSync:  false,
		InitRepo:  true,
	}); err != nil {
		t.Fatalf("SaveConnector remote-b: %v", err)
	}

	m1, err := svc.MigrateLocation(ctx, MigrateLocationRequest{
		Source:      "local",
		Destination: "remote-a",
	})
	if err != nil {
		t.Fatalf("MigrateLocation local->remote-a: %v", err)
	}
	if m1.SnapshotsTransferred != 1 || m1.BlobsTransferred == 0 {
		t.Fatalf("unexpected m1 report: %+v", m1)
	}

	m2, err := svc.MigrateLocation(ctx, MigrateLocationRequest{
		Source:           "remote-a",
		Destination:      "remote-b",
		SwitchAutoSync:   true,
		DeactivateSource: true,
	})
	if err != nil {
		t.Fatalf("MigrateLocation remote-a->remote-b: %v", err)
	}
	if m2.SnapshotsTransferred != 1 {
		t.Fatalf("expected 1 snapshot transferred remote-a->remote-b, got %+v", m2)
	}
	if !slices.Contains(m2.AutoSyncRemotes, "remote-b") || slices.Contains(m2.AutoSyncRemotes, "remote-a") {
		t.Fatalf("expected auto-sync switched from remote-a to remote-b, got %v", m2.AutoSyncRemotes)
	}

	// 3. Toggle SetConnectorAutoSync directly.
	autoList, err := svc.SetConnectorAutoSync(ctx, "remote-b", false)
	if err != nil {
		t.Fatalf("SetConnectorAutoSync disable: %v", err)
	}
	if slices.Contains(autoList, "remote-b") {
		t.Fatalf("expected remote-b removed from auto-sync: %v", autoList)
	}
}
