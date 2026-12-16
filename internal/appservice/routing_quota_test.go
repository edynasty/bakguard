package appservice

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/bakguard/internal/config"
)

func TestDirectToTargetRoutingAndQuotas(t *testing.T) {
	ctx := context.Background()
	root, svc := setupIsolatedEnv(t)

	remoteDir := filepath.Join(root, "remote-cloud")
	if err := os.MkdirAll(remoteDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.InitVault(ctx, InitVaultRequest{
		Encrypt: false,
	}); err != nil {
		t.Fatalf("InitVault: %v", err)
	}

	// Register a remote location.
	if _, err := svc.SaveConnector(ctx, ConnectorSaveRequest{
		Name:     "nas-main",
		Type:     "local",
		Path:     remoteDir,
		Encrypt:  true,
		InitRepo: true,
	}); err != nil {
		t.Fatalf("SaveConnector: %v", err)
	}

	// Configure default routing: send directly to nas-main WITHOUT keeping local blobs (不落本机).
	ov, err := svc.SetDefaultRouting(ctx, DefaultRoutingRequest{
		PrimaryTarget: "nas-main",
		KeepLocalCopy: false,
	})
	if err != nil {
		t.Fatalf("SetDefaultRouting: %v", err)
	}
	if ov.PrimaryTarget != "nas-main" || ov.KeepLocalCopy {
		t.Fatalf("unexpected overview routing: primary=%q keepLocal=%v", ov.PrimaryTarget, ov.KeepLocalCopy)
	}

	// Add a custom routing rule for *.env files.
	if _, err := svc.SaveRoutingRule(ctx, config.RoutingRule{
		ID:            "rule-env",
		Name:          "Secrets to NAS",
		Enabled:       true,
		PathGlob:      "**/*.env",
		Target:        "nas-main",
		KeepLocalCopy: false,
	}); err != nil {
		t.Fatalf("SaveRoutingRule: %v", err)
	}

	// Evaluate route.
	dec, err := svc.EvaluateRoute(ctx, EvaluateRouteRequest{
		Path: "/Users/demo/app/.env",
	})
	if err != nil {
		t.Fatalf("EvaluateRoute: %v", err)
	}
	if dec.RuleID != "rule-env" || dec.PrimaryTarget != "nas-main" || dec.KeepLocalCopy {
		t.Fatalf("unexpected route decision: %+v", dec)
	}

	// Save a snapshot directly to remote without leaving local blobs.
	sampleFile := filepath.Join(root, "workspace", "app.conf")
	if err := os.MkdirAll(filepath.Dir(sampleFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sampleFile, []byte("port=8080\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	saveResp, err := svc.SaveSnapshot(ctx, SaveSnapshotRequest{
		Path:   sampleFile,
		Reason: "direct remote save test",
	})
	if err != nil {
		t.Fatalf("SaveSnapshot direct remote: %v", err)
	}
	if saveResp.Manifest == nil || saveResp.Manifest.SnapshotID == "" {
		t.Fatalf("expected saved manifest, got %+v", saveResp)
	}

	// Verify local catalog records HasLocalBlobs=false and remote=nas-main.
	listResp, err := svc.ListSnapshots(ctx, ListSnapshotsRequest{Limit: 10})
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	if len(listResp.Snapshots) != 1 {
		t.Fatalf("expected 1 snapshot, got %d", len(listResp.Snapshots))
	}
	snap := listResp.Snapshots[0]
	if snap.HasLocalBlobs {
		t.Fatalf("expected HasLocalBlobs=false for direct remote save, got true")
	}
	if len(snap.Remotes) != 1 || snap.Remotes[0] != "nas-main" {
		t.Fatalf("expected remotes=[nas-main], got %v", snap.Remotes)
	}

	// Verify quotas return local + nas-main with TotalBytes > 0.
	quotas, err := svc.ListLocationQuotas(ctx)
	if err != nil {
		t.Fatalf("ListLocationQuotas: %v", err)
	}
	if len(quotas) != 2 {
		t.Fatalf("expected 2 quotas (local + nas-main), got %d", len(quotas))
	}
	for _, q := range quotas {
		if !q.Supported || q.TotalBytes <= 0 {
			t.Errorf("expected supported quota with TotalBytes>0 for %q, got %+v", q.Name, q)
		}
	}

	// Delete the custom routing rule and verify clean removal.
	rulesAfter, err := svc.DeleteRoutingRule(ctx, "rule-env")
	if err != nil {
		t.Fatalf("DeleteRoutingRule: %v", err)
	}
	if len(rulesAfter) != 0 {
		t.Fatalf("expected 0 routing rules after delete, got %d", len(rulesAfter))
	}
}
