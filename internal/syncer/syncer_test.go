package syncer_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/crypto"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/store/local"
	"github.com/edynasty/bakguard/internal/syncer"
)

func initTestRepo(t *testing.T, name string, encrypt bool, dek []byte) *cas.Repo {
	t.Helper()
	st, err := local.New(name, "local", t.TempDir())
	if err != nil {
		t.Fatalf("local.New %s: %v", name, err)
	}
	repo, err := cas.InitRepo(context.Background(), st, cas.InitOptions{
		Encrypt: encrypt,
		DEK:     dek,
	})
	if err != nil {
		t.Fatalf("cas.InitRepo %s: %v", name, err)
	}
	return repo
}

func openTestCatalog(t *testing.T) *catalog.Catalog {
	t.Helper()
	cat, err := catalog.Open(filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatalf("catalog.Open: %v", err)
	}
	t.Cleanup(func() { _ = cat.Close() })
	return cat
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestSyncAdditiveAndSensitiveBlock(t *testing.T) {
	ctx := context.Background()
	localRepo := initTestRepo(t, "local", false, nil)
	cat := openTestCatalog(t)
	eng := &snapshot.Engine{Repo: localRepo, Catalog: cat, HostID: "mac-1"}

	workDir := t.TempDir()
	envFile := filepath.Join(workDir, ".env")
	docFile := filepath.Join(workDir, "notes.txt")
	writeTestFile(t, envFile, []byte("SECRET_TOKEN=ghp_1234567890abcdefghijklmnopqrstuvwx\n"))
	writeTestFile(t, docFile, []byte("non-sensitive notes\n"))

	sensSnap, err := eng.Save(ctx, snapshot.SaveOptions{
		Path:   envFile,
		Reason: "backup .env",
	})
	if err != nil {
		t.Fatalf("Save sensitive: %v", err)
	}
	plainSnap, err := eng.Save(ctx, snapshot.SaveOptions{
		Path:   docFile,
		Reason: "backup notes",
	})
	if err != nil {
		t.Fatalf("Save plain: %v", err)
	}

	// 1. Push sensitive snapshot to unencrypted remote must fail with ErrSensitivePlaintextBlocked
	// and must NOT upload the sensitive blob or manifest!
	unencRemote := initTestRepo(t, "unenc-cloud", false, nil)
	unencCfg := config.RemoteConfig{Name: "unenc-cloud", Type: "webdav"}
	_, err = syncer.Push(ctx, localRepo, cat, unencRemote, unencCfg, syncer.PushOptions{
		SnapshotIDs: []string{sensSnap.SnapshotID},
	})
	if !errors.Is(err, syncer.ErrSensitivePlaintextBlocked) {
		t.Fatalf("Push sensitive to unencrypted remote err = %v, want ErrSensitivePlaintextBlocked", err)
	}
	if has, _ := unencRemote.HasBlob(ctx, sensSnap.Entries[0].SHA256); has {
		t.Fatal("sensitive blob was uploaded despite ErrSensitivePlaintextBlocked")
	}
	if mKeys, _ := unencRemote.ListManifestKeys(ctx); len(mKeys) != 0 {
		t.Fatalf("unencrypted remote has %d manifests despite block", len(mKeys))
	}

	// 2. Same push succeeds to encrypted remote!
	dek, _, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK: %v", err)
	}
	encRemote := initTestRepo(t, "enc-cloud", true, dek)
	encCfg := config.RemoteConfig{Name: "enc-cloud", Type: "s3", Encrypt: true}
	repEnc, err := syncer.Push(ctx, localRepo, cat, encRemote, encCfg, syncer.PushOptions{})
	if err != nil {
		t.Fatalf("Push to encrypted remote: %v", err)
	}
	if len(repEnc.ManifestsSynced) != 2 {
		t.Fatalf("Push encrypted ManifestsSynced = %v, want 2", repEnc.ManifestsSynced)
	}

	// Verify catalog records synced remote name.
	_, _, remotes, err := cat.GetSnapshot(sensSnap.SnapshotID)
	if err != nil || len(remotes) != 1 || remotes[0] != "enc-cloud" {
		t.Fatalf("catalog remotes = (%v, %v), want [enc-cloud]", remotes, err)
	}

	// 3. Push sensitive snapshot to trusted private server (Type: "server", TrustPrivate: true) is allowed!
	trustServer := initTestRepo(t, "aio-server", false, nil)
	trustCfg := config.RemoteConfig{Name: "aio-server", Type: "server", TrustPrivate: true}
	if _, err := syncer.Push(ctx, localRepo, cat, trustServer, trustCfg, syncer.PushOptions{}); err != nil {
		t.Fatalf("Push to trust_private server: %v", err)
	}

	// 4. Strictly additive: deleting local snapshot & pushing again does NOT delete it from remote!
	if _, err := eng.Prune(ctx, snapshot.PruneOptions{SnapshotIDs: []string{plainSnap.SnapshotID}}); err != nil {
		t.Fatalf("local Prune: %v", err)
	}
	if _, err := syncer.Push(ctx, localRepo, cat, encRemote, encCfg, syncer.PushOptions{}); err != nil {
		t.Fatalf("second Push after local Prune: %v", err)
	}
	if _, err := encRemote.GetManifest(ctx, plainSnap.HostID, plainSnap.SnapshotID); err != nil {
		t.Fatalf("remote manifest was deleted on Push (not additive!): %v", err)
	}
}

func TestSyncPullIndexAndOnDemandRestore(t *testing.T) {
	ctx := context.Background()

	// Machine A saves a snapshot and pushes to shared encrypted remote.
	dek, _, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK: %v", err)
	}
	remoteRepo := initTestRepo(t, "cloud-remote", true, dek)
	remoteCfg := config.RemoteConfig{Name: "cloud-remote", Type: "s3", Encrypt: true}

	machineARepo := initTestRepo(t, "machine-a", false, nil)
	machineACat := openTestCatalog(t)
	engA := &snapshot.Engine{Repo: machineARepo, Catalog: machineACat, HostID: "host-a"}

	srcDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "app.conf")
	origContent := []byte("listen 8080;\nserver_name example.com;\n")
	writeTestFile(t, srcFile, origContent)

	snapA, err := engA.Save(ctx, snapshot.SaveOptions{
		Path:   srcFile,
		Reason: "machine-a config",
	})
	if err != nil {
		t.Fatalf("Save on machine A: %v", err)
	}
	if _, err := syncer.Push(ctx, machineARepo, machineACat, remoteRepo, remoteCfg, syncer.PushOptions{}); err != nil {
		t.Fatalf("Push from machine A: %v", err)
	}

	// Machine B pulls index only!
	machineBRepo := initTestRepo(t, "machine-b", false, nil)
	machineBCat := openTestCatalog(t)
	pullRep, err := syncer.Pull(ctx, machineBRepo, machineBCat, remoteRepo, remoteCfg, syncer.PullOptions{
		IndexOnly: true,
	})
	if err != nil {
		t.Fatalf("Pull(IndexOnly): %v", err)
	}
	if len(pullRep.ManifestsSynced) != 1 || pullRep.BlobsTransferred != 0 {
		t.Fatalf("Pull(IndexOnly) report unexpected: %+v", pullRep)
	}

	_, hasLocal, remotes, err := machineBCat.GetSnapshot(snapA.SnapshotID)
	if err != nil {
		t.Fatalf("GetSnapshot on machine B: %v", err)
	}
	if hasLocal {
		t.Fatal("IndexOnly Pull marked has_local_blobs=true, want false")
	}
	if len(remotes) != 1 || remotes[0] != "cloud-remote" {
		t.Fatalf("machine B catalog remotes = %v, want [cloud-remote]", remotes)
	}
	if ok, _ := machineBRepo.HasBlob(ctx, snapA.Entries[0].SHA256); ok {
		t.Fatal("IndexOnly Pull downloaded blob to local repo")
	}

	// Restore on machine B hydrates blob on demand via FetchBlobFromRemotes!
	engB := &snapshot.Engine{
		Repo:    machineBRepo,
		Catalog: machineBCat,
		HostID:  "host-b",
		BlobFetcher: func(ctx context.Context, snapshotID, sha256Hex string, dst io.Writer) error {
			return syncer.FetchBlobFromRemotes(ctx, snapshotID, sha256Hex, dst, []syncer.NamedRepo{
				{Name: "cloud-remote", Repo: remoteRepo},
			})
		},
	}

	restoreDest := filepath.Join(t.TempDir(), "restored-app.conf")
	res, err := engB.Restore(ctx, snapshot.RestoreOptions{
		SnapshotID: snapA.SnapshotID,
		To:         restoreDest,
	})
	if err != nil {
		t.Fatalf("on-demand Restore on machine B: %v", err)
	}
	if len(res.RestoredFiles) != 1 {
		t.Fatalf("RestoredFiles = %v, want 1 file", res.RestoredFiles)
	}
	got, err := os.ReadFile(restoreDest)
	if err != nil || !bytes.Equal(got, origContent) {
		t.Fatalf("restored bytes = (%q, %v), want %q", string(got), err, string(origContent))
	}

	// On-demand Diff also hydrates remote-only blob cleanly.
	writeTestFile(t, restoreDest, []byte("listen 9090;\nserver_name example.com;\n"))
	diffRes, err := engB.Diff(ctx, snapA.SnapshotID, restoreDest)
	if err != nil {
		t.Fatalf("on-demand Diff: %v", err)
	}
	if !diffRes.HasChanges || len(diffRes.Entries) != 1 || diffRes.Entries[0].Status != snapshot.DiffModified {
		t.Fatalf("on-demand Diff unexpected: %+v", diffRes)
	}

	// FetchBlobFromRemotes skips missing/corrupt first remote without corrupting dst and falls back to healthy remote.
	corruptRepo := initTestRepo(t, "corrupt-first", false, nil)
	badKey, _ := cas.BlobKey(snapA.Entries[0].SHA256)
	if err := corruptRepo.Store().Put(ctx, badKey, bytes.NewReader([]byte("not-bkg1-corrupt")), 16); err != nil {
		t.Fatalf("put corrupt blob: %v", err)
	}
	var fetched bytes.Buffer
	if err := syncer.FetchBlobFromRemotes(ctx, snapA.SnapshotID, snapA.Entries[0].SHA256, &fetched, []syncer.NamedRepo{
		{Name: "missing", Repo: machineBRepo},
		{Name: "corrupt-first", Repo: corruptRepo},
		{Name: "cloud-remote", Repo: remoteRepo},
	}); err != nil {
		t.Fatalf("FetchBlobFromRemotes fallback failed: %v", err)
	}
	if !bytes.Equal(fetched.Bytes(), origContent) {
		t.Fatalf("FetchBlobFromRemotes returned %q, want %q", fetched.String(), string(origContent))
	}

	// Full Pull (IndexOnly: false) hydrates localRepo and updates catalog has_local_blobs=true.
	fullPullRep, err := syncer.Pull(ctx, machineBRepo, machineBCat, remoteRepo, remoteCfg, syncer.PullOptions{
		IndexOnly: false,
	})
	if err != nil {
		t.Fatalf("Pull(IndexOnly=false): %v", err)
	}
	if fullPullRep.BlobsTransferred != 1 || len(fullPullRep.ManifestsSynced) != 1 {
		t.Fatalf("Pull(IndexOnly=false) report unexpected: %+v", fullPullRep)
	}
	_, hasLocalAfter, _, err := machineBCat.GetSnapshot(snapA.SnapshotID)
	if err != nil || !hasLocalAfter {
		t.Fatalf("after full Pull, has_local_blobs=%v err=%v", hasLocalAfter, err)
	}
}

func TestSyncCrossKeyDetectsCorruptedSourceBlob(t *testing.T) {
	ctx := context.Background()

	// Unencrypted local vault -> E2E-encrypted cloud remote (cross-key path).
	localRepo := initTestRepo(t, "local-plain", false, nil)
	cat := openTestCatalog(t)
	eng := &snapshot.Engine{Repo: localRepo, Catalog: cat, HostID: "mac-1"}

	srcFile := filepath.Join(t.TempDir(), "payload.txt")
	orig := []byte("critical database dump content\n")
	writeFileSum := sha256.Sum256(orig)
	wantHex := hex.EncodeToString(writeFileSum[:])
	writeTestFile(t, srcFile, orig)

	m, err := eng.Save(ctx, snapshot.SaveOptions{
		Path:   srcFile,
		Reason: "before corruption test",
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Corrupt the source blob in localRepo by swapping in a valid BKG1 stream for different plaintext.
	badBytes := []byte("tampered-different-content\n")
	badHex, _, err := localRepo.PutBlob(ctx, bytes.NewReader(badBytes), int64(len(badBytes)))
	if err != nil {
		t.Fatalf("PutBlob badBytes: %v", err)
	}
	badKey, _ := cas.BlobKey(badHex)
	wantKey, _ := cas.BlobKey(wantHex)
	rc, err := localRepo.Store().Get(ctx, badKey)
	if err != nil {
		t.Fatalf("get badKey: %v", err)
	}
	badEncoded, _ := io.ReadAll(rc)
	_ = rc.Close()
	if err := localRepo.Store().Put(ctx, wantKey, bytes.NewReader(badEncoded), int64(len(badEncoded))); err != nil {
		t.Fatalf("overwrite local blob: %v", err)
	}

	dek, _, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK: %v", err)
	}
	encRemote := initTestRepo(t, "enc-remote", true, dek)
	encCfg := config.RemoteConfig{Name: "enc-remote", Type: "s3", Encrypt: true}

	// Push MUST abort with checksum verification error and NOT upload corrupt blob or manifest!
	if _, err := syncer.Push(ctx, localRepo, cat, encRemote, encCfg, syncer.PushOptions{
		SnapshotIDs: []string{m.SnapshotID},
		Now:         time.Now().UTC(),
	}); err == nil {
		t.Fatal("cross-key Push succeeded with corrupted source blob, want error")
	}
	if blobs, _ := encRemote.ListBlobKeys(ctx); len(blobs) != 0 {
		t.Fatalf("encrypted remote received %d blob(s) despite corrupted source", len(blobs))
	}
	if manifests, _ := encRemote.ListManifestKeys(ctx); len(manifests) != 0 {
		t.Fatalf("encrypted remote received %d manifest(s) despite corrupted source", len(manifests))
	}

	// Also verify same-key fast path works cleanly when both repos share the same DEK.
	encA := initTestRepo(t, "enc-a", true, dek)
	encB := initTestRepo(t, "enc-b", true, dek)
	catA := openTestCatalog(t)
	engA := &snapshot.Engine{Repo: encA, Catalog: catA, HostID: "mac-a"}
	mSame, err := engA.Save(ctx, snapshot.SaveOptions{Path: srcFile, Reason: "same-key sync"})
	if err != nil {
		t.Fatalf("Save on encA: %v", err)
	}
	rep, err := syncer.Push(ctx, encA, catA, encB, config.RemoteConfig{Name: "enc-b", Type: "sftp", Encrypt: true}, syncer.PushOptions{})
	if err != nil {
		t.Fatalf("same-key Push: %v", err)
	}
	if rep.BlobsTransferred != 1 || len(rep.ManifestsSynced) != 1 {
		t.Fatalf("same-key Push report unexpected: %+v", rep)
	}
	var out bytes.Buffer
	if err := encB.GetBlob(ctx, mSame.Entries[0].SHA256, &out); err != nil || !bytes.Equal(out.Bytes(), orig) {
		t.Fatalf("encB GetBlob failed: err=%v len=%d", err, out.Len())
	}
}

func TestSyncPushConcurrentAndProgress(t *testing.T) {
	ctx := context.Background()
	localRepo := initTestRepo(t, "local", false, nil)
	remoteRepo := initTestRepo(t, "cloud", false, nil)
	cat := openTestCatalog(t)
	eng := &snapshot.Engine{Repo: localRepo, Catalog: cat, HostID: "mac-conc"}

	workDir := t.TempDir()
	sharedContent := bytes.Repeat([]byte("shared-payload-"), 1024)
	for i := range 8 {
		p := filepath.Join(workDir, "file-"+strconv.Itoa(i)+".txt")
		if i < 3 {
			// First 3 snapshots share identical content to exercise concurrent in-flight blob dedup.
			writeTestFile(t, p, sharedContent)
		} else {
			writeTestFile(t, p, bytes.Repeat([]byte("unique-"+strconv.Itoa(i)+"-"), 512))
		}
		if _, err := eng.Save(ctx, snapshot.SaveOptions{
			Path:   p,
			Reason: "concurrent test " + strconv.Itoa(i),
		}); err != nil {
			t.Fatalf("Save %d: %v", i, err)
		}
	}

	var (
		mu       sync.Mutex
		seenDone int
		sawStart bool
		lastSnap syncer.ProgressSnapshot
	)
	rep, err := syncer.Push(ctx, localRepo, cat, remoteRepo, config.RemoteConfig{Name: "cloud", Type: "local"}, syncer.PushOptions{
		Concurrency: 4,
		OnProgress: func(ps syncer.ProgressSnapshot) {
			mu.Lock()
			defer mu.Unlock()
			lastSnap = ps
			for _, it := range ps.Items {
				if it.Status == "uploading" {
					sawStart = true
				}
			}
			if ps.Completed > seenDone {
				seenDone = ps.Completed
			}
		},
	})
	if err != nil {
		t.Fatalf("concurrent Push: %v", err)
	}
	if len(rep.ManifestsSynced) != 8 {
		t.Fatalf("expected 8 manifests synced, got %d", len(rep.ManifestsSynced))
	}
	// 1 shared blob + 5 unique blobs = 6 transferred, 2 deduped.
	if rep.BlobsTransferred != 6 || rep.BlobsDeduped != 2 {
		t.Fatalf("expected 6 transferred and 2 deduped blobs, got transferred=%d deduped=%d", rep.BlobsTransferred, rep.BlobsDeduped)
	}
	if !sawStart || seenDone != 8 || lastSnap.Total != 8 || lastSnap.Completed != 8 {
		t.Fatalf("unexpected progress trace: sawStart=%v seenDone=%d lastSnap=%+v", sawStart, seenDone, lastSnap)
	}
	for id, it := range lastSnap.Items {
		if it.Status != "done" || it.Progress != 1.0 {
			t.Fatalf("item %s not marked done at 1.0: %+v", id, it)
		}
	}
}

func TestSyncPushSingleSnapshotParallelBlobsAndStats(t *testing.T) {
	ctx := context.Background()
	localRepo := initTestRepo(t, "local", false, nil)
	remoteRepo := initTestRepo(t, "cloud", false, nil)
	cat := openTestCatalog(t)
	eng := &snapshot.Engine{Repo: localRepo, Catalog: cat, HostID: "mac-blob-par"}

	snapDir := filepath.Join(t.TempDir(), "multi")
	for i := range 12 {
		writeTestFile(t, filepath.Join(snapDir, "part-"+strconv.Itoa(i)+".txt"), bytes.Repeat([]byte("blob-"+strconv.Itoa(i)+"-"), 128))
	}
	if _, err := eng.Save(ctx, snapshot.SaveOptions{Path: snapDir, Reason: "multi-file snapshot"}); err != nil {
		t.Fatalf("Save dir: %v", err)
	}

	var (
		mu       sync.Mutex
		lastSnap syncer.ProgressSnapshot
		maxAct   int
	)
	rep, err := syncer.Push(ctx, localRepo, cat, remoteRepo, config.RemoteConfig{Name: "cloud", Type: "local"}, syncer.PushOptions{
		Concurrency: 6,
		OnProgress: func(ps syncer.ProgressSnapshot) {
			mu.Lock()
			defer mu.Unlock()
			lastSnap = ps
			if ps.ActiveWorkers > maxAct {
				maxAct = ps.ActiveWorkers
			}
		},
	})
	if err != nil {
		t.Fatalf("Push multi-file: %v", err)
	}
	if len(rep.ManifestsSynced) != 1 || rep.BlobsTransferred != 12 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if lastSnap.BlobsTotal != 12 || lastSnap.BlobsDone != 12 || lastSnap.BlobsTransferred != 12 {
		t.Fatalf("unexpected blob telemetry: %+v", lastSnap)
	}
	if rep.Stats == nil || rep.Stats.SnapshotsSynced != 1 || rep.Stats.BlobsTransferred != 12 || rep.Stats.DurationMs < 1 || rep.Stats.AvgSpeedBps <= 0 {
		t.Fatalf("unexpected transfer stats: %+v", rep.Stats)
	}
	if maxAct < 1 {
		t.Fatalf("expected active worker count >= 1, got %d", maxAct)
	}
}
