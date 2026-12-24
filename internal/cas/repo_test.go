package cas_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/crypto"
	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/gdrive"
	"github.com/edynasty/bakguard/internal/store/icloud"
	"github.com/edynasty/bakguard/internal/store/local"
	"github.com/edynasty/bakguard/internal/store/onedrive"
)

type faultLockStore struct {
	*local.Store
	mu              sync.Mutex
	onGet           func(ctx context.Context, key string) error
	onAfterPutIfAbs func(ctx context.Context, key string)
}

func (f *faultLockStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	f.mu.Lock()
	hook := f.onGet
	f.mu.Unlock()
	if hook != nil {
		if err := hook(ctx, key); err != nil {
			return nil, err
		}
	}
	return f.Store.Get(ctx, key)
}

func (f *faultLockStore) PutIfAbsent(ctx context.Context, key string, r io.Reader, size int64) error {
	err := f.Store.PutIfAbsent(ctx, key, r, size)
	if err == nil {
		f.mu.Lock()
		hook := f.onAfterPutIfAbs
		f.mu.Unlock()
		if hook != nil {
			hook(ctx, key)
		}
	}
	return err
}

type nonSeekerReader struct {
	r io.Reader
}

func (n nonSeekerReader) Read(p []byte) (int, error) {
	return n.r.Read(p)
}

func TestRetentionAndKeyHelpers(t *testing.T) {
	cases := []struct {
		in      string
		want    cas.RetentionClass
		wantTTL time.Duration
		hasTTL  bool
	}{
		{"ephemeral", cas.RetentionEphemeral, 7 * 24 * time.Hour, true},
		{"working", cas.RetentionWorking, 30 * 24 * time.Hour, true},
		{"milestone", cas.RetentionMilestone, 180 * 24 * time.Hour, true},
		{"archive", cas.RetentionArchive, 0, false},
	}
	for _, tc := range cases {
		got, err := cas.ParseRetentionClass(tc.in)
		if err != nil {
			t.Fatalf("ParseRetentionClass(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseRetentionClass(%q) = %q, want %q", tc.in, got, tc.want)
		}
		ttl, ok := cas.DefaultTTL(got)
		if ok != tc.hasTTL || ttl != tc.wantTTL {
			t.Fatalf("DefaultTTL(%q) = (%v, %v), want (%v, %v)", got, ttl, ok, tc.wantTTL, tc.hasTTL)
		}
	}

	if _, err := cas.ParseRetentionClass("unknown"); err == nil {
		t.Fatal("ParseRetentionClass(unknown) succeeded, want error")
	}

	validHash := strings.Repeat("a", 64)
	bk, err := cas.BlobKey(validHash)
	if err != nil {
		t.Fatalf("BlobKey valid failed: %v", err)
	}
	if bk != "blobs/sha256/aa/aa/"+validHash {
		t.Fatalf("BlobKey = %q, unexpected layout", bk)
	}
	for _, bad := range []string{"", "abc", strings.Repeat("A", 64), strings.Repeat("g", 64), "../" + strings.Repeat("a", 61)} {
		if _, err := cas.BlobKey(bad); err == nil {
			t.Fatalf("BlobKey(%q) succeeded, want error", bad)
		}
	}

	mk, err := cas.ManifestKey("mac-m4", "01K5X8M4R9A2B3C4D5E6F7G8H9")
	if err != nil {
		t.Fatalf("ManifestKey valid failed: %v", err)
	}
	if mk != "manifests/mac-m4/01K5X8M4R9A2B3C4D5E6F7G8H9.json" {
		t.Fatalf("ManifestKey = %q", mk)
	}
	if _, err := cas.ManifestKey("../bad", "snap1"); err == nil {
		t.Fatal("ManifestKey traversal succeeded, want error")
	}

	lk, err := cas.LockKey("abc123")
	if err != nil {
		t.Fatalf("LockKey valid failed: %v", err)
	}
	if lk != "locks/gc-abc123.json" {
		t.Fatalf("LockKey = %q", lk)
	}
}

func TestCASRepoEncryptedAndPlainDedup(t *testing.T) {
	ctx := context.Background()

	// 1. Plain (unencrypted) repository
	plainStore, err := local.New("plain", "local", t.TempDir())
	if err != nil {
		t.Fatalf("local.New plain: %v", err)
	}
	plainRepo, err := cas.InitRepo(ctx, plainStore, cas.InitOptions{Encrypt: false})
	if err != nil {
		t.Fatalf("InitRepo plain: %v", err)
	}
	if plainRepo.Encrypted() {
		t.Fatal("plainRepo.Encrypted() = true, want false")
	}
	if plainRepo.Config().SchemaVersion != cas.SchemaVersion {
		t.Fatalf("SchemaVersion = %d, want %d", plainRepo.Config().SchemaVersion, cas.SchemaVersion)
	}
	if plainRepo.Config().Encryption.Mode != cas.EncryptionModeNone {
		t.Fatalf("plain Encryption.Mode = %q, want %q", plainRepo.Config().Encryption.Mode, cas.EncryptionModeNone)
	}

	// Re-open plain repo.
	reopenedPlain, err := cas.OpenRepo(ctx, plainStore, nil)
	if err != nil {
		t.Fatalf("OpenRepo plain: %v", err)
	}
	// OpenRepo with unexpected DEK on plain repo should fail.
	dummyDEK, _, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK: %v", err)
	}
	if _, err := cas.OpenRepo(ctx, plainStore, dummyDEK); err == nil {
		t.Fatal("OpenRepo plain with DEK succeeded, want error")
	}

	// Plain PutBlob dedup + streaming (non-seeker reader) + GetBlob verification.
	payloadPlain := bytes.Repeat([]byte("bakguard-plain-cas-payload-0123456789\n"), 40000) // ~1.5 MiB
	wantSum := sha256.Sum256(payloadPlain)
	wantHex := hex.EncodeToString(wantSum[:])

	gotHex, deduped, err := reopenedPlain.PutBlob(ctx, nonSeekerReader{r: bytes.NewReader(payloadPlain)}, -1)
	if err != nil {
		t.Fatalf("plain PutBlob #1: %v", err)
	}
	if deduped {
		t.Fatal("plain PutBlob #1 deduped = true, want false")
	}
	if gotHex != wantHex {
		t.Fatalf("plain PutBlob sha256 = %q, want %q", gotHex, wantHex)
	}

	gotHex2, deduped2, err := reopenedPlain.PutBlob(ctx, bytes.NewReader(payloadPlain), int64(len(payloadPlain)))
	if err != nil {
		t.Fatalf("plain PutBlob #2: %v", err)
	}
	if !deduped2 || gotHex2 != wantHex {
		t.Fatalf("plain PutBlob #2 = (%q, %v), want (%q, true)", gotHex2, deduped2, wantHex)
	}

	var gotBuf bytes.Buffer
	if err := reopenedPlain.GetBlob(ctx, wantHex, &gotBuf); err != nil {
		t.Fatalf("plain GetBlob: %v", err)
	}
	if !bytes.Equal(gotBuf.Bytes(), payloadPlain) {
		t.Fatal("plain GetBlob returned corrupted bytes")
	}

	// 0-byte blob works cleanly.
	emptyHex, dedupEmpty, err := reopenedPlain.PutBlob(ctx, bytes.NewReader(nil), 0)
	if err != nil || dedupEmpty {
		t.Fatalf("empty PutBlob = (%q, %v, %v)", emptyHex, dedupEmpty, err)
	}
	var emptyOut bytes.Buffer
	if err := reopenedPlain.GetBlob(ctx, emptyHex, &emptyOut); err != nil || emptyOut.Len() != 0 {
		t.Fatalf("empty GetBlob = (len=%d, err=%v)", emptyOut.Len(), err)
	}

	// Tamper plain blob by swapping another valid BKG1 blob into its key -> GetBlob rejects checksum mismatch.
	blobKey, err := cas.BlobKey(wantHex)
	if err != nil {
		t.Fatalf("BlobKey: %v", err)
	}
	emptyBlobKey, _ := cas.BlobKey(emptyHex)
	rcEmpty, err := plainStore.Get(ctx, emptyBlobKey)
	if err != nil {
		t.Fatalf("plainStore.Get empty: %v", err)
	}
	emptyEncoded, _ := io.ReadAll(rcEmpty)
	_ = rcEmpty.Close()
	if err := plainStore.Put(ctx, blobKey, bytes.NewReader(emptyEncoded), int64(len(emptyEncoded))); err != nil {
		t.Fatalf("tamper plain blob: %v", err)
	}
	if err := reopenedPlain.GetBlob(ctx, wantHex, io.Discard); err == nil {
		t.Fatal("GetBlob succeeded on swapped plain blob, want checksum mismatch error")
	}

	// Plain manifest stored as plain JSON.
	now := time.Now().UTC().Truncate(time.Second)
	exp := now.Add(30 * 24 * time.Hour)
	m := &cas.ManifestV1{
		SchemaVersion:  cas.SchemaVersion,
		SnapshotID:     "01K5X8M4R9A2B3C4D5E6F7G8H9",
		CreatedAt:      now,
		HostID:         "host-a",
		Hostname:       "host-a.local",
		OS:             "darwin",
		SourcePath:     "/tmp/test.yaml",
		SourceType:     "file",
		RetentionClass: cas.RetentionWorking,
		ExpiresAt:      &exp,
		ContentHash:    "sha256:" + emptyHex,
		TotalSize:      0,
		FileCount:      1,
		Entries: []cas.Entry{
			{RelPath: "test.yaml", Mode: 0o644, ModTime: now, Size: 0, SHA256: emptyHex},
		},
	}
	if err := reopenedPlain.PutManifest(ctx, m); err != nil {
		t.Fatalf("plain PutManifest: %v", err)
	}
	mk, _ := cas.ManifestKey(m.HostID, m.SnapshotID)
	rawManifestRC, err := plainStore.Get(ctx, mk)
	if err != nil {
		t.Fatalf("plainStore.Get manifest: %v", err)
	}
	rawManifestBytes, _ := io.ReadAll(rawManifestRC)
	_ = rawManifestRC.Close()
	if !json.Valid(rawManifestBytes) {
		t.Fatalf("plain manifest is not valid JSON: %q", string(rawManifestBytes))
	}
	gotM, err := reopenedPlain.GetManifest(ctx, m.HostID, m.SnapshotID)
	if err != nil {
		t.Fatalf("plain GetManifest: %v", err)
	}
	if gotM.SnapshotID != m.SnapshotID || gotM.SourcePath != m.SourcePath {
		t.Fatalf("plain GetManifest mismatch: %+v", gotM)
	}

	// 2. Encrypted repository (with passphrase wrap & DEK verification)
	encStore, err := local.New("enc", "local", t.TempDir())
	if err != nil {
		t.Fatalf("local.New enc: %v", err)
	}
	dek, keyID, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK: %v", err)
	}
	encRepo, err := cas.InitRepo(ctx, encStore, cas.InitOptions{
		Encrypt:    true,
		DEK:        dek,
		Passphrase: "vault-secret-passphrase",
	})
	if err != nil {
		t.Fatalf("InitRepo enc: %v", err)
	}
	if !encRepo.Encrypted() || encRepo.KeyID() != keyID {
		t.Fatalf("encRepo encrypted=%v keyID=%q want true/%q", encRepo.Encrypted(), encRepo.KeyID(), keyID)
	}
	if encRepo.Config().Encryption.Mode != cas.EncryptionModeAES256GCM {
		t.Fatalf("enc Encryption.Mode = %q", encRepo.Config().Encryption.Mode)
	}

	// Missing or wrong DEK rejected by OpenRepo.
	if _, err := cas.OpenRepo(ctx, encStore, nil); err == nil {
		t.Fatal("OpenRepo enc without DEK succeeded, want error")
	}
	if _, err := cas.OpenRepo(ctx, encStore, dummyDEK); err == nil {
		t.Fatal("OpenRepo enc with wrong DEK succeeded, want error")
	}
	if _, err := cas.OpenRepoWithPassphrase(ctx, encStore, "wrong-pass"); err == nil {
		t.Fatal("OpenRepoWithPassphrase wrong pass succeeded, want error")
	}
	openedByPass, err := cas.OpenRepoWithPassphrase(ctx, encStore, "vault-secret-passphrase")
	if err != nil {
		t.Fatalf("OpenRepoWithPassphrase failed: %v", err)
	}

	// PutBlob encrypted (both non-seeker and seeker, >2 MiB multi-chunk BKG1).
	encPayload := bytes.Repeat([]byte("secret-multi-chunk-stream-data-9876543210\n"), 60000) // ~2.5 MiB
	encSum := sha256.Sum256(encPayload)
	encWantHex := hex.EncodeToString(encSum[:])

	gotEncHex1, encDedup1, err := openedByPass.PutBlob(ctx, nonSeekerReader{r: bytes.NewReader(encPayload)}, -1)
	if err != nil {
		t.Fatalf("enc PutBlob #1: %v", err)
	}
	if encDedup1 || gotEncHex1 != encWantHex {
		t.Fatalf("enc PutBlob #1 = (%q, %v), want (%q, false)", gotEncHex1, encDedup1, encWantHex)
	}
	gotEncHex2, encDedup2, err := openedByPass.PutBlob(ctx, bytes.NewReader(encPayload), int64(len(encPayload)))
	if err != nil {
		t.Fatalf("enc PutBlob #2: %v", err)
	}
	if !encDedup2 || gotEncHex2 != encWantHex {
		t.Fatalf("enc PutBlob #2 = (%q, %v), want (%q, true)", gotEncHex2, encDedup2, encWantHex)
	}

	var decBuf bytes.Buffer
	if err := openedByPass.GetBlob(ctx, encWantHex, &decBuf); err != nil {
		t.Fatalf("enc GetBlob: %v", err)
	}
	if !bytes.Equal(decBuf.Bytes(), encPayload) {
		t.Fatal("enc GetBlob returned wrong bytes")
	}

	// Encrypted manifest must be wrapped in BKG1, NOT plain JSON.
	if err := openedByPass.PutManifest(ctx, m); err != nil {
		t.Fatalf("enc PutManifest: %v", err)
	}
	encMRC, err := encStore.Get(ctx, mk)
	if err != nil {
		t.Fatalf("encStore.Get manifest: %v", err)
	}
	encMBytes, _ := io.ReadAll(encMRC)
	_ = encMRC.Close()
	if !bytes.HasPrefix(encMBytes, []byte("BKG1")) {
		t.Fatal("encrypted manifest is not wrapped in BKG1 envelope")
	}
	gotEncM, err := openedByPass.GetManifest(ctx, m.HostID, m.SnapshotID)
	if err != nil {
		t.Fatalf("enc GetManifest: %v", err)
	}
	if gotEncM.SnapshotID != m.SnapshotID {
		t.Fatalf("enc GetManifest mismatch: %+v", gotEncM)
	}

	// CopyRawBlob between two encrypted repos with identical DEK.
	mirrorStore, _ := local.New("mirror", "local", t.TempDir())
	mirrorRepo, err := cas.InitRepo(ctx, mirrorStore, cas.InitOptions{Encrypt: true, DEK: dek})
	if err != nil {
		t.Fatalf("InitRepo mirror: %v", err)
	}
	if err := openedByPass.CopyRawBlob(ctx, mirrorRepo, encWantHex); err != nil {
		t.Fatalf("CopyRawBlob: %v", err)
	}
	var mirrorDec bytes.Buffer
	if err := mirrorRepo.GetBlob(ctx, encWantHex, &mirrorDec); err != nil || !bytes.Equal(mirrorDec.Bytes(), encPayload) {
		t.Fatalf("mirror GetBlob failed or mismatched: err=%v", err)
	}
	// CopyRawBlob to repo with different key must fail.
	otherStore, _ := local.New("other", "local", t.TempDir())
	otherRepo, _ := cas.InitRepo(ctx, otherStore, cas.InitOptions{Encrypt: true, DEK: dummyDEK})
	if err := openedByPass.CopyRawBlob(ctx, otherRepo, encWantHex); err == nil {
		t.Fatal("CopyRawBlob across mismatched DEKs succeeded, want error")
	}

	// Tamper encrypted blob ciphertext -> GetBlob rejects.
	encBlobKey, _ := cas.BlobKey(encWantHex)
	rawEncRC, err := encStore.Get(ctx, encBlobKey)
	if err != nil {
		t.Fatalf("encStore.Get blob: %v", err)
	}
	rawEncBytes, _ := io.ReadAll(rawEncRC)
	_ = rawEncRC.Close()
	tampered := append([]byte(nil), rawEncBytes...)
	tampered[len(tampered)-5] ^= 0x55
	if err := encStore.Put(ctx, encBlobKey, bytes.NewReader(tampered), int64(len(tampered))); err != nil {
		t.Fatalf("write tampered enc blob: %v", err)
	}
	if err := openedByPass.GetBlob(ctx, encWantHex, io.Discard); err == nil {
		t.Fatal("enc GetBlob succeeded on tampered ciphertext, want error")
	}

	// ListManifestKeys, DeleteManifest, ListBlobKeys, DeleteBlob.
	mKeys, err := openedByPass.ListManifestKeys(ctx)
	if err != nil || len(mKeys) != 1 || mKeys[0].Key != mk {
		t.Fatalf("ListManifestKeys = (%+v, %v), want [%s]", mKeys, err, mk)
	}
	bKeys, err := openedByPass.ListBlobKeys(ctx)
	if err != nil || len(bKeys) != 1 || bKeys[0].Key != encBlobKey {
		t.Fatalf("ListBlobKeys = (%+v, %v), want [%s]", bKeys, err, encBlobKey)
	}
	if err := openedByPass.DeleteManifest(ctx, m.HostID, m.SnapshotID); err != nil {
		t.Fatalf("DeleteManifest: %v", err)
	}
	if _, err := openedByPass.GetManifest(ctx, m.HostID, m.SnapshotID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetManifest after delete err = %v, want ErrNotFound", err)
	}
	if err := openedByPass.DeleteBlob(ctx, encWantHex); err != nil {
		t.Fatalf("DeleteBlob: %v", err)
	}
	if ok, err := openedByPass.HasBlob(ctx, encWantHex); err != nil || ok {
		t.Fatalf("HasBlob after delete = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestCASGCLockAndSyncDirGuard(t *testing.T) {
	ctx := context.Background()

	// 1. AtomicLocker blocks concurrent GC lock; Release allows re-acquire; expired lock is reaped.
	s, err := local.New("gc-local", "local", t.TempDir())
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	repo, err := cas.InitRepo(ctx, s, cas.InitOptions{})
	if err != nil {
		t.Fatalf("InitRepo: %v", err)
	}

	lease1, err := repo.AcquireGCLock(ctx, "host-1", 5*time.Second, false)
	if err != nil {
		t.Fatalf("AcquireGCLock #1: %v", err)
	}

	// Concurrent contender must be blocked.
	if _, err := repo.AcquireGCLock(ctx, "host-2", 5*time.Second, false); !errors.Is(err, cas.ErrGCLocked) {
		t.Fatalf("AcquireGCLock #2 err = %v, want ErrGCLocked", err)
	}

	// Race test: N goroutines race for lock simultaneously; at most 1 wins after release.
	if err := lease1.Release(ctx); err != nil {
		t.Fatalf("Release #1: %v", err)
	}

	const contenders = 8
	var wg sync.WaitGroup
	wins := make(chan *cas.LockLease, contenders)
	errs := make(chan error, contenders)
	for i := range contenders {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			l, err := repo.AcquireGCLock(ctx, "host-race", 5*time.Second, false)
			if err != nil {
				errs <- err
				return
			}
			wins <- l
		}(i)
	}
	wg.Wait()
	close(wins)
	close(errs)

	if len(wins) != 1 {
		t.Fatalf("concurrent AcquireGCLock winners = %d, want 1", len(wins))
	}
	for err := range errs {
		if !errors.Is(err, cas.ErrGCLocked) {
			t.Fatalf("concurrent loser err = %v, want ErrGCLocked", err)
		}
	}
	winner := <-wins
	if err := winner.Release(ctx); err != nil {
		t.Fatalf("Release winner: %v", err)
	}

	// Expired lock is reaped on next AcquireGCLock.
	shortLease, err := repo.AcquireGCLock(ctx, "host-stale", 25*time.Millisecond, false)
	if err != nil {
		t.Fatalf("AcquireGCLock short: %v", err)
	}
	time.Sleep(45 * time.Millisecond)

	freshLease, err := repo.AcquireGCLock(ctx, "host-reaper", 5*time.Second, false)
	if err != nil {
		t.Fatalf("AcquireGCLock after expiry: %v", err)
	}
	// Releasing old expired lease must NOT delete freshLease's lock!
	if err := shortLease.Release(ctx); err != nil {
		t.Fatalf("stale Release: %v", err)
	}
	if _, err := repo.AcquireGCLock(ctx, "host-intruder", 5*time.Second, false); !errors.Is(err, cas.ErrGCLocked) {
		t.Fatalf("AcquireGCLock after stale release err = %v, want ErrGCLocked (fresh lock still held)", err)
	}
	if err := freshLease.Release(ctx); err != nil {
		t.Fatalf("Release freshLease: %v", err)
	}

	// 2. Desktop Sync stores (icloud, gdrive-sync, onedrive-sync) reject AcquireGCLock unless forceSingleHost == true.
	icStore, err := icloud.New("icloud-remote", t.TempDir())
	if err != nil {
		t.Fatalf("icloud.New: %v", err)
	}
	gdStore, err := gdrive.NewSyncStore("gdrive-remote", t.TempDir())
	if err != nil {
		t.Fatalf("gdrive.NewSyncStore: %v", err)
	}
	odStore, err := onedrive.NewSyncStore("onedrive-remote", t.TempDir())
	if err != nil {
		t.Fatalf("onedrive.NewSyncStore: %v", err)
	}
	for _, syncStore := range []store.Store{icStore, gdStore, odStore} {
		syncRepo, err := cas.InitRepo(ctx, syncStore, cas.InitOptions{})
		if err != nil {
			t.Fatalf("InitRepo %s: %v", syncStore.Type(), err)
		}
		if _, err := syncRepo.AcquireGCLock(ctx, "mac-1", 5*time.Second, false); !errors.Is(err, cas.ErrSyncDirGCBlocked) {
			t.Fatalf("%s AcquireGCLock(forceSingleHost=false) err = %v, want ErrSyncDirGCBlocked", syncStore.Type(), err)
		}
		syncLease, err := syncRepo.AcquireGCLock(ctx, "mac-1", 5*time.Second, true)
		if err != nil {
			t.Fatalf("%s AcquireGCLock(forceSingleHost=true): %v", syncStore.Type(), err)
		}
		if err := syncLease.Release(ctx); err != nil {
			t.Fatalf("%s Release: %v", syncStore.Type(), err)
		}
	}
}

func TestCASGCLockContextAndTransportErrors(t *testing.T) {
	ctx := context.Background()
	base, err := local.New("gc-fault", "local", t.TempDir())
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	fs := &faultLockStore{Store: base}
	repo, err := cas.InitRepo(ctx, fs, cas.InitOptions{})
	if err != nil {
		t.Fatalf("InitRepo: %v", err)
	}

	// Hold an active lock so contenders enter acquireAtomic -> readLockObjectRetry on locks/gc-active.json.
	lease, err := repo.AcquireGCLock(ctx, "holder", 10*time.Second, false)
	if err != nil {
		t.Fatalf("AcquireGCLock holder: %v", err)
	}
	defer func() { _ = lease.Release(context.Background()) }()

	// 1. Canceled context during lock inspection must propagate context.Canceled (NOT ErrGCLocked).
	cancelCtx, cancel := context.WithCancel(ctx)
	fs.mu.Lock()
	fs.onGet = func(_ context.Context, key string) error {
		if key == "locks/gc-active.json" {
			cancel()
			return context.Canceled
		}
		return nil
	}
	fs.mu.Unlock()
	if _, err := repo.AcquireGCLock(cancelCtx, "contender", 5*time.Second, false); !errors.Is(err, context.Canceled) || errors.Is(err, cas.ErrGCLocked) {
		t.Fatalf("AcquireGCLock canceled err = %v, want context.Canceled and NOT ErrGCLocked", err)
	}

	// 2. Non-ErrNotFound transport failure must propagate directly (NOT ErrGCLocked).
	errTransport := errors.New("simulated network reset")
	fs.mu.Lock()
	fs.onGet = func(_ context.Context, key string) error {
		if key == "locks/gc-active.json" {
			return errTransport
		}
		return nil
	}
	fs.mu.Unlock()
	if _, err := repo.AcquireGCLock(ctx, "contender", 5*time.Second, false); !errors.Is(err, errTransport) || errors.Is(err, cas.ErrGCLocked) {
		t.Fatalf("AcquireGCLock transport err = %v, want errTransport and NOT ErrGCLocked", err)
	}

	// 3. Canceled context during reapAndCheckExistingLocks on a non-active gc-*.json lock must propagate context.Canceled.
	otherKey, _ := cas.LockKey("other-host")
	otherPayload, _ := json.Marshal(cas.LockInfo{
		LockID:    "01OTHERLOCK000000000000000",
		HostID:    "other-host",
		PID:       1,
		CreatedAt: time.Now().UTC(),
		ExpiresAt: time.Now().UTC().Add(time.Minute),
	})
	if err := base.Put(ctx, otherKey, bytes.NewReader(otherPayload), int64(len(otherPayload))); err != nil {
		t.Fatalf("put other lock: %v", err)
	}
	cancelCtx2, cancel2 := context.WithCancel(ctx)
	fs.mu.Lock()
	fs.onGet = func(_ context.Context, key string) error {
		if key == otherKey {
			cancel2()
			return context.Canceled
		}
		return nil
	}
	fs.mu.Unlock()
	if _, err := repo.AcquireGCLock(cancelCtx2, "contender", 5*time.Second, false); !errors.Is(err, context.Canceled) || errors.Is(err, cas.ErrGCLocked) {
		t.Fatalf("AcquireGCLock reap canceled err = %v, want context.Canceled and NOT ErrGCLocked", err)
	}
	fs.mu.Lock()
	fs.onGet = nil
	fs.mu.Unlock()
	_ = base.Delete(ctx, otherKey)
}

func TestCASGCLockConcurrentExpiredReap(t *testing.T) {
	ctx := context.Background()
	base, err := local.New("gc-expired-race", "local", t.TempDir())
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	fs := &faultLockStore{Store: base}
	repo, err := cas.InitRepo(ctx, fs, cas.InitOptions{})
	if err != nil {
		t.Fatalf("InitRepo: %v", err)
	}

	// 1. Two-phase barrier test: simulate concurrent expired lock reaping + verification of ownership.
	if _, err := repo.AcquireGCLock(ctx, "stale-host", 20*time.Millisecond, false); err != nil {
		t.Fatalf("AcquireGCLock stale: %v", err)
	}
	time.Sleep(35 * time.Millisecond)

	const contenders = 12
	start := make(chan struct{})
	var wg sync.WaitGroup
	wins := make(chan *cas.LockLease, contenders)
	errs := make(chan error, contenders)
	for i := range contenders {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			l, err := repo.AcquireGCLock(ctx, "reaper-race", 5*time.Second, false)
			if err != nil {
				errs <- err
				return
			}
			wins <- l
		}(i)
	}
	close(start)
	wg.Wait()
	close(wins)
	close(errs)

	if len(wins) != 1 {
		t.Fatalf("concurrent expired AcquireGCLock winners = %d, want exactly 1", len(wins))
	}
	for err := range errs {
		if !errors.Is(err, cas.ErrGCLocked) {
			t.Fatalf("concurrent expired loser err = %v, want ErrGCLocked", err)
		}
	}
	winner := <-wins
	// Ensure the active lock object on disk actually belongs to the single winner.
	rc, err := base.Get(ctx, winner.Key())
	if err != nil {
		t.Fatalf("get winning lock: %v", err)
	}
	var onDisk cas.LockInfo
	if err := json.NewDecoder(rc).Decode(&onDisk); err != nil {
		_ = rc.Close()
		t.Fatalf("decode winning lock: %v", err)
	}
	_ = rc.Close()
	if onDisk.LockID != winner.Info().LockID {
		t.Fatalf("on-disk lock_id = %q, winner lock_id = %q", onDisk.LockID, winner.Info().LockID)
	}
	if err := winner.Release(ctx); err != nil {
		t.Fatalf("release winner: %v", err)
	}

	// 2. If another writer replaces locks/gc-active.json right after PutIfAbsent succeeds,
	// AcquireGCLock must detect the ownership mismatch on read-back and reject with ErrGCLocked.
	hijackPayload, _ := json.Marshal(cas.LockInfo{
		LockID:    "01HIJACKEDLOCK000000000000",
		HostID:    "hijacker",
		PID:       999,
		CreatedAt: time.Now().UTC(),
		ExpiresAt: time.Now().UTC().Add(time.Minute),
	})
	fs.mu.Lock()
	fs.onAfterPutIfAbs = func(hookCtx context.Context, key string) {
		if key == "locks/gc-active.json" {
			_ = base.Put(hookCtx, key, bytes.NewReader(hijackPayload), int64(len(hijackPayload)))
		}
	}
	fs.mu.Unlock()
	if _, err := repo.AcquireGCLock(ctx, "victim", 5*time.Second, false); !errors.Is(err, cas.ErrGCLocked) {
		t.Fatalf("AcquireGCLock after lock hijack err = %v, want ErrGCLocked", err)
	}
	fs.mu.Lock()
	fs.onAfterPutIfAbs = nil
	fs.mu.Unlock()
}

func TestPutBlobKnownHash(t *testing.T) {
	ctx := context.Background()
	st, err := local.New("local", "local", t.TempDir())
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	dek, _, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK: %v", err)
	}
	repo, err := cas.InitRepo(ctx, st, cas.InitOptions{Encrypt: true, DEK: dek})
	if err != nil {
		t.Fatalf("InitRepo: %v", err)
	}

	payload := []byte("known-hash-streaming-payload")
	sum := sha256.Sum256(payload)
	wantHex := hex.EncodeToString(sum[:])

	if err := repo.PutBlobKnownHash(ctx, bytes.NewReader(payload), wantHex); err != nil {
		t.Fatalf("PutBlobKnownHash valid: %v", err)
	}
	var got bytes.Buffer
	if err := repo.GetBlob(ctx, wantHex, &got); err != nil {
		t.Fatalf("GetBlob: %v", err)
	}
	if !bytes.Equal(got.Bytes(), payload) {
		t.Fatalf("GetBlob = %q, want %q", got.Bytes(), payload)
	}

	wrongHex := strings.Repeat("0", 64)
	if err := repo.PutBlobKnownHash(ctx, bytes.NewReader(payload), wrongHex); !errors.Is(err, cas.ErrBlobChecksumMismatch) {
		t.Fatalf("PutBlobKnownHash mismatch err = %v, want ErrBlobChecksumMismatch", err)
	}
	if has, _ := repo.HasBlob(ctx, wrongHex); has {
		t.Fatal("mismatched blob must not exist in store")
	}
}
