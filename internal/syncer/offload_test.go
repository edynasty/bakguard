package syncer_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/syncer"
)

func TestOffloadSyncedLocal(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)

	saveOne := func(t *testing.T, eng *snapshot.Engine, name, content string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), name)
		writeTestFile(t, p, []byte(content))
		m, err := eng.Save(ctx, snapshot.SaveOptions{Path: p, Reason: "test offload"})
		if err != nil {
			t.Fatalf("Save(%s): %v", name, err)
		}
		return m.SnapshotID
	}

	t.Run("offloads and invokes gc when primary synced and keep_local_copy false", func(t *testing.T) {
		localRepo := initTestRepo(t, "local", false, nil)
		cat := openTestCatalog(t)
		eng := &snapshot.Engine{Repo: localRepo, Catalog: cat, HostID: "mac-1"}
		idSynced := saveOne(t, eng, "a.txt", "alpha")
		idUnsynced := saveOne(t, eng, "b.txt", "beta")

		if err := cat.MarkRemote(idSynced, "cloud-a", now); err != nil {
			t.Fatalf("MarkRemote: %v", err)
		}

		keepLocal := false
		cfg := &config.Config{
			Defaults: config.DefaultsConfig{
				PrimaryTarget: "cloud-a",
				KeepLocalCopy: &keepLocal,
			},
			Remotes: []config.RemoteConfig{
				{Name: "cloud-a", Type: "gdrive", Encrypt: true},
			},
		}

		gcCalled := false
		rep, err := syncer.OffloadSyncedLocal(ctx, cfg, localRepo, cat, func(ctx context.Context) (int64, error) {
			gcCalled = true
			res, gcErr := eng.GC(ctx, snapshot.GCOptions{GraceWindow: -1, ForceSingleHost: true})
			if gcErr != nil {
				return 0, gcErr
			}
			return res.ReclaimedBytes, nil
		})
		if err != nil {
			t.Fatalf("OffloadSyncedLocal: %v", err)
		}
		if !gcCalled {
			t.Fatal("expected gcFn to be called")
		}
		if len(rep.OffloadedIDs) != 1 || rep.OffloadedIDs[0] != idSynced {
			t.Fatalf("OffloadedIDs = %v, want [%s]", rep.OffloadedIDs, idSynced)
		}
		_, hasLocalSynced, _, _ := cat.GetSnapshot(idSynced)
		_, hasLocalUnsynced, _, _ := cat.GetSnapshot(idUnsynced)
		if hasLocalSynced {
			t.Fatal("expected synced snapshot to have has_local_blobs=false")
		}
		if !hasLocalUnsynced {
			t.Fatal("expected unsynced snapshot to remain local")
		}
		if keys, err := localRepo.ListManifestKeys(ctx); err != nil || len(keys) != 1 {
			t.Fatalf("local manifests = %d err=%v, want 1", len(keys), err)
		}
	})

	t.Run("does not offload when keep_local_copy true", func(t *testing.T) {
		localRepo := initTestRepo(t, "local", false, nil)
		cat := openTestCatalog(t)
		eng := &snapshot.Engine{Repo: localRepo, Catalog: cat, HostID: "mac-1"}
		id := saveOne(t, eng, "a.txt", "alpha")
		_ = cat.MarkRemote(id, "cloud-a", now)

		keepLocal := true
		cfg := &config.Config{
			Defaults: config.DefaultsConfig{
				PrimaryTarget: "cloud-a",
				KeepLocalCopy: &keepLocal,
			},
			Remotes: []config.RemoteConfig{
				{Name: "cloud-a", Type: "gdrive", Encrypt: true},
			},
		}
		gcCalled := false
		rep, err := syncer.OffloadSyncedLocal(ctx, cfg, localRepo, cat, func(context.Context) (int64, error) {
			gcCalled = true
			return 0, nil
		})
		if err != nil {
			t.Fatalf("OffloadSyncedLocal: %v", err)
		}
		if gcCalled || len(rep.OffloadedIDs) != 0 {
			t.Fatalf("expected no offload, got rep=%+v gcCalled=%v", rep, gcCalled)
		}
	})

	t.Run("does not offload when primary target is local", func(t *testing.T) {
		localRepo := initTestRepo(t, "local", false, nil)
		cat := openTestCatalog(t)
		eng := &snapshot.Engine{Repo: localRepo, Catalog: cat, HostID: "mac-1"}
		id := saveOne(t, eng, "a.txt", "alpha")
		_ = cat.MarkRemote(id, "cloud-a", now)

		keepLocal := false
		cfg := &config.Config{
			Defaults: config.DefaultsConfig{
				PrimaryTarget: "local",
				KeepLocalCopy: &keepLocal,
			},
			Remotes: []config.RemoteConfig{
				{Name: "cloud-a", Type: "gdrive", Encrypt: true},
			},
		}
		rep, err := syncer.OffloadSyncedLocal(ctx, cfg, localRepo, cat, nil)
		if err != nil {
			t.Fatalf("OffloadSyncedLocal: %v", err)
		}
		if len(rep.OffloadedIDs) != 0 {
			t.Fatalf("expected no offload for primary=local, got %+v", rep)
		}
	})

	t.Run("requires non-blocked replicas but skips blocked unencrypted replica for sensitive snapshot", func(t *testing.T) {
		localRepo := initTestRepo(t, "local", false, nil)
		cat := openTestCatalog(t)
		eng := &snapshot.Engine{Repo: localRepo, Catalog: cat, HostID: "mac-1"}
		idPlain := saveOne(t, eng, "plain.txt", "hello world")
		idSens := saveOne(t, eng, ".env", "SECRET_TOKEN=ghp_1234567890abcdefghijklmnopqrstuvwx\n")
		_ = cat.MarkRemote(idPlain, "cloud-enc", now)
		_ = cat.MarkRemote(idSens, "cloud-enc", now)

		keepLocal := false
		cfg := &config.Config{
			Defaults: config.DefaultsConfig{
				PrimaryTarget:   "cloud-enc",
				KeepLocalCopy:   &keepLocal,
				AutoSyncRemotes: []string{"cloud-unenc"},
			},
			Remotes: []config.RemoteConfig{
				{Name: "cloud-enc", Type: "gdrive", Encrypt: true},
				{Name: "cloud-unenc", Type: "webdav", Encrypt: false},
			},
		}
		rep, err := syncer.OffloadSyncedLocal(ctx, cfg, localRepo, cat, nil)
		if err != nil {
			t.Fatalf("OffloadSyncedLocal: %v", err)
		}
		if len(rep.OffloadedIDs) != 1 || rep.OffloadedIDs[0] != idSens {
			t.Fatalf("OffloadedIDs = %v, want only sensitive [%s] (plain still needs cloud-unenc)", rep.OffloadedIDs, idSens)
		}
		_, hasPlain, _, _ := cat.GetSnapshot(idPlain)
		_, hasSens, _, _ := cat.GetSnapshot(idSens)
		if !hasPlain || hasSens {
			t.Fatalf("hasPlain=%v hasSens=%v, want true/false", hasPlain, hasSens)
		}
	})
}
