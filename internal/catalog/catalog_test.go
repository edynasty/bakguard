package catalog_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
)

func TestCatalogFTS5SearchAndRemoteOnly(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "nested", "catalog.db")
	cat, err := catalog.Open(dbPath)
	if err != nil {
		t.Fatalf("catalog.Open: %v", err)
	}
	defer func() {
		if err := cat.Close(); err != nil {
			t.Fatalf("cat.Close: %v", err)
		}
	}()

	baseTime := time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC)
	expWorking := baseTime.Add(30 * 24 * time.Hour)
	expExpired := baseTime.Add(-1 * time.Hour)

	hashShared := strings.Repeat("1", 64)
	hashA := strings.Repeat("2", 64)
	hashB := strings.Repeat("3", 64)
	hashRemote := strings.Repeat("4", 64)

	m1 := &cas.ManifestV1{
		SchemaVersion:  cas.SchemaVersion,
		SnapshotID:     "01K5X8M4R9A2B3C4D5E6F7G801",
		CreatedAt:      baseTime,
		HostID:         "macbook-pro-m4",
		Hostname:       "tang-mac.local",
		OS:             "darwin",
		SourcePath:     "/Users/tang/aio/Flower_SS_merged.yaml",
		SourceType:     "file",
		ProjectRoot:    "/Users/tang/aio",
		ProjectName:    "aio",
		Git:            cas.GitMeta{IsRepo: true, Branch: "main", Commit: "abc123", Dirty: true, FileIgnored: true},
		Reason:         "before updating krtls-proxy urltest rules",
		Actor:          "agent:antigravity",
		SessionID:      "sess-1",
		Origin:         "agent",
		RetentionClass: cas.RetentionWorking,
		ExpiresAt:      &expWorking,
		Tags:           []string{"aio", "proxy-config"},
		Sensitive:      true,
		SensitivityReasons: []string{
			"secret_token_pattern",
		},
		ContentHash: "sha256:" + hashA,
		TotalSize:   2200,
		FileCount:   2,
		Entries: []cas.Entry{
			{RelPath: "Flower_SS_merged.yaml", Mode: 0o600, ModTime: baseTime, Size: 1200, SHA256: hashA, Sensitive: true},
			{RelPath: "shared.txt", Mode: 0o644, ModTime: baseTime, Size: 1000, SHA256: hashShared},
		},
	}

	// Expired local snapshot with identical source_path & content_hash as m1 should not satisfy FindUnexpired.
	mExpired := &cas.ManifestV1{
		SchemaVersion:  cas.SchemaVersion,
		SnapshotID:     "01K5X8M4R9A2B3C4D5E6F7G802",
		CreatedAt:      baseTime.Add(-8 * 24 * time.Hour),
		HostID:         "macbook-pro-m4",
		Hostname:       "tang-mac.local",
		OS:             "darwin",
		SourcePath:     "/Users/tang/aio/.env",
		SourceType:     "file",
		ProjectRoot:    "/Users/tang/aio",
		ProjectName:    "aio",
		Reason:         "ephemeral before rotate",
		Actor:          "human:tang",
		RetentionClass: cas.RetentionEphemeral,
		ExpiresAt:      &expExpired,
		Tags:           []string{"env"},
		Sensitive:      true,
		ContentHash:    "sha256:" + hashB,
		TotalSize:      500,
		FileCount:      1,
		Entries: []cas.Entry{
			{RelPath: ".env", Mode: 0o600, ModTime: baseTime, Size: 500, SHA256: hashB, Sensitive: true},
		},
	}

	// Remote-only snapshot (has_local_blobs = false) with archive retention (no expiry).
	mRemote := &cas.ManifestV1{
		SchemaVersion:  cas.SchemaVersion,
		SnapshotID:     "01K5X8M4R9A2B3C4D5E6F7G803",
		CreatedAt:      baseTime.Add(2 * time.Hour),
		HostID:         "linux-vps",
		Hostname:       "vps.internal",
		OS:             "linux",
		SourcePath:     "/etc/nginx/nginx.conf",
		SourceType:     "file",
		ProjectName:    "infra",
		Reason:         "production tls migration",
		Actor:          "agent:claude",
		RetentionClass: cas.RetentionArchive,
		ExpiresAt:      nil,
		Tags:           []string{"nginx", "prod"},
		Sensitive:      false,
		ContentHash:    "sha256:" + hashRemote,
		TotalSize:      1800,
		FileCount:      2,
		Entries: []cas.Entry{
			{RelPath: "nginx.conf", Mode: 0o644, ModTime: baseTime, Size: 800, SHA256: hashRemote},
			// Duplicate blob sha256 with m1 to verify deduplicated UniqueBlobSize in Stats().
			{RelPath: "shared.txt", Mode: 0o644, ModTime: baseTime, Size: 1000, SHA256: hashShared},
		},
	}

	if err := cat.UpsertSnapshot(m1, true); err != nil {
		t.Fatalf("UpsertSnapshot m1: %v", err)
	}
	if err := cat.UpsertSnapshot(mExpired, true); err != nil {
		t.Fatalf("UpsertSnapshot mExpired: %v", err)
	}
	if err := cat.UpsertSnapshot(mRemote, false); err != nil {
		t.Fatalf("UpsertSnapshot mRemote: %v", err)
	}

	// Mark remote sync and verify re-upserting m1 preserves snapshot_remotes!
	if err := cat.MarkRemote(m1.SnapshotID, "aio-server", baseTime.Add(time.Minute)); err != nil {
		t.Fatalf("MarkRemote m1: %v", err)
	}
	if err := cat.MarkRemote(mRemote.SnapshotID, "icloud", baseTime.Add(2*time.Hour)); err != nil {
		t.Fatalf("MarkRemote mRemote: %v", err)
	}
	if err := cat.UpsertSnapshot(m1, true); err != nil {
		t.Fatalf("re-UpsertSnapshot m1: %v", err)
	}

	gotM1, hasLocal, remotes, err := cat.GetSnapshot(m1.SnapshotID)
	if err != nil {
		t.Fatalf("GetSnapshot m1: %v", err)
	}
	if !hasLocal || gotM1.SnapshotID != m1.SnapshotID {
		t.Fatalf("GetSnapshot m1 = (hasLocal=%v, id=%q)", hasLocal, gotM1.SnapshotID)
	}
	if len(remotes) != 1 || remotes[0] != "aio-server" {
		t.Fatalf("GetSnapshot m1 remotes = %v, want [aio-server]", remotes)
	}

	_, hasLocalRemote, remoteNames, err := cat.GetSnapshot(mRemote.SnapshotID)
	if err != nil {
		t.Fatalf("GetSnapshot mRemote: %v", err)
	}
	if hasLocalRemote || len(remoteNames) != 1 || remoteNames[0] != "icloud" {
		t.Fatalf("GetSnapshot mRemote = (hasLocal=%v, remotes=%v)", hasLocalRemote, remoteNames)
	}

	if _, _, _, err := cat.GetSnapshot("missing-id"); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("GetSnapshot missing err = %v, want ErrNotFound", err)
	}

	// FTS5 queries including tricky punctuation (., /, -, :, ").
	for _, ftsQ := range []string{
		"Flower_SS_merged.yaml",
		"krtls-proxy",
		"agent:antigravity",
		"/Users/tang/aio/Flower_SS_merged.yaml",
		"proxy-config",
		`urltest "rules`,
		"urlte*",
	} {
		res, err := cat.Find(catalog.FindQuery{Query: ftsQ})
		if err != nil {
			t.Fatalf("Find(Query=%q) error: %v", ftsQ, err)
		}
		if len(res) != 1 || res[0].SnapshotID != m1.SnapshotID {
			t.Fatalf("Find(Query=%q) = %+v, want [m1]", ftsQ, res)
		}
	}

	// Path query matching multiple snapshots and tricky edge-case punctuation queries must not error.
	if res, err := cat.Find(catalog.FindQuery{Query: "/Users/tang/aio"}); err != nil || len(res) != 2 {
		t.Fatalf("Find(Query=/Users/tang/aio) = (%d, %v), want 2", len(res), err)
	}
	for _, weirdQ := range []string{`""""`, "*", "**", "---", "col:val:2", "NOT", "AND", "OR", "NEAR"} {
		if _, err := cat.Find(catalog.FindQuery{Query: weirdQ}); err != nil {
			t.Fatalf("Find(Query=%q) returned FTS5 error: %v", weirdQ, err)
		}
	}

	// Filter queries.
	res, err := cat.Find(catalog.FindQuery{SourcePath: m1.SourcePath})
	if err != nil || len(res) != 1 || res[0].SnapshotID != m1.SnapshotID {
		t.Fatalf("Find SourcePath = (%+v, %v), want [m1]", res, err)
	}
	res, err = cat.Find(catalog.FindQuery{PathPrefix: "/Users/tang/aio"})
	if err != nil || len(res) != 2 {
		t.Fatalf("Find PathPrefix = (%d, %v), want 2", len(res), err)
	}
	res, err = cat.Find(catalog.FindQuery{PathGlob: "*.conf"})
	if err != nil || len(res) != 1 || res[0].SnapshotID != mRemote.SnapshotID {
		t.Fatalf("Find PathGlob = (%+v, %v), want [mRemote]", res, err)
	}
	res, err = cat.Find(catalog.FindQuery{Project: "aio", HostID: "macbook-pro-m4", Actor: "agent:antigravity", Tag: "proxy-config", RetentionClass: cas.RetentionWorking})
	if err != nil || len(res) != 1 || res[0].SnapshotID != m1.SnapshotID {
		t.Fatalf("Find combined filters = (%+v, %v), want [m1]", res, err)
	}
	res, err = cat.Find(catalog.FindQuery{ContentHash: m1.ContentHash})
	if err != nil || len(res) != 1 || res[0].SnapshotID != m1.SnapshotID {
		t.Fatalf("Find ContentHash = (%+v, %v), want [m1]", res, err)
	}
	sensTrue := true
	res, err = cat.Find(catalog.FindQuery{Sensitive: &sensTrue})
	if err != nil || len(res) != 2 {
		t.Fatalf("Find Sensitive=true len=%d err=%v, want 2", len(res), err)
	}
	res, err = cat.Find(catalog.FindQuery{Remote: "icloud"})
	if err != nil || len(res) != 1 || res[0].SnapshotID != mRemote.SnapshotID {
		t.Fatalf("Find Remote=icloud = (%+v, %v), want [mRemote]", res, err)
	}
	res, err = cat.Find(catalog.FindQuery{Since: baseTime.Add(time.Minute), Until: baseTime.Add(3 * time.Hour)})
	if err != nil || len(res) != 1 || res[0].SnapshotID != mRemote.SnapshotID {
		t.Fatalf("Find Since/Until = (%+v, %v), want [mRemote]", res, err)
	}
	res, err = cat.Find(catalog.FindQuery{Limit: 1})
	if err != nil || len(res) != 1 || res[0].SnapshotID != mRemote.SnapshotID {
		t.Fatalf("Find Limit=1 = (%+v, %v), want newest [mRemote]", res, err)
	}

	// FindUnexpiredBySourceHash: finds m1, skips expired mExpired, skips remote-only mRemote!
	foundUnexp, err := cat.FindUnexpiredBySourceHash(m1.SourcePath, m1.ContentHash, baseTime)
	if err != nil || foundUnexp == nil || foundUnexp.SnapshotID != m1.SnapshotID {
		t.Fatalf("FindUnexpiredBySourceHash(m1) = (%+v, %v), want m1", foundUnexp, err)
	}
	if _, ok, err := cat.FindUnexpiredSnapshotID(m1.SourcePath, m1.ContentHash, baseTime); err != nil || !ok {
		t.Fatalf("FindUnexpiredSnapshotID(m1) = (%v, %v), want true", ok, err)
	}
	if expRes, err := cat.FindUnexpiredBySourceHash(mExpired.SourcePath, mExpired.ContentHash, baseTime); err != nil || expRes != nil {
		t.Fatalf("FindUnexpiredBySourceHash(expired) = (%+v, %v), want (nil, nil)", expRes, err)
	}
	if remRes, err := cat.FindUnexpiredBySourceHash(mRemote.SourcePath, mRemote.ContentHash, baseTime); err != nil || remRes != nil {
		t.Fatalf("FindUnexpiredBySourceHash(remote-only) = (%+v, %v), want (nil, nil)", remRes, err)
	}

	// ListExpired: only mExpired (not m1, not archive mRemote).
	expired, err := cat.ListExpired(baseTime)
	if err != nil || len(expired) != 1 || expired[0].SnapshotID != mExpired.SnapshotID {
		t.Fatalf("ListExpired = (%+v, %v), want [mExpired]", expired, err)
	}

	// Stats check (3 snapshots, 2 local, 1 remote-only, 1 local-only, 4 unique blobs: hashA(1200)+hashShared(1000)+hashB(500)+hashRemote(800) = 3500).
	st, err := cat.Stats()
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st.SnapshotCount != 3 || st.LocalSnapshotCount != 2 || st.RemoteOnlyCount != 1 || st.LocalOnlyCount != 1 {
		t.Fatalf("Stats counts = %+v", st)
	}
	if st.UniqueBlobCount != 4 || st.UniqueBlobSize != 3500 {
		t.Fatalf("Stats dedup = (count=%d, size=%d), want (4, 3500)", st.UniqueBlobCount, st.UniqueBlobSize)
	}

	// SetHasLocalBlobs updates mRemote to local.
	if err := cat.SetHasLocalBlobs(mRemote.SnapshotID, true); err != nil {
		t.Fatalf("SetHasLocalBlobs: %v", err)
	}
	_, hasLocalAfter, _, err := cat.GetSnapshot(mRemote.SnapshotID)
	if err != nil || !hasLocalAfter {
		t.Fatalf("after SetHasLocalBlobs, hasLocal=%v err=%v", hasLocalAfter, err)
	}

	// DeleteSnapshot removes m1 from main tables AND FTS5.
	if err := cat.DeleteSnapshot(m1.SnapshotID); err != nil {
		t.Fatalf("DeleteSnapshot m1: %v", err)
	}
	if _, _, _, err := cat.GetSnapshot(m1.SnapshotID); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("GetSnapshot after delete err = %v, want ErrNotFound", err)
	}
	afterDel, err := cat.Find(catalog.FindQuery{Query: "Flower_SS_merged.yaml"})
	if err != nil || len(afterDel) != 0 {
		t.Fatalf("FTS5 after delete = (%+v, %v), want empty", afterDel, err)
	}
}

func TestCatalogFindHostPrefixEscapingAndLimit(t *testing.T) {
	cat, err := catalog.Open(filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatalf("catalog.Open: %v", err)
	}
	defer func() { _ = cat.Close() }()

	baseTime := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	upsert := func(id, hostID string, offset time.Duration) {
		t.Helper()
		m := &cas.ManifestV1{
			SchemaVersion:  cas.SchemaVersion,
			SnapshotID:     id,
			CreatedAt:      baseTime.Add(offset),
			HostID:         hostID,
			SourcePath:     "/work/" + hostID,
			SourceType:     "file",
			RetentionClass: cas.RetentionWorking,
			ContentHash:    "sha256:" + strings.Repeat("a", 64),
			TotalSize:      10,
			FileCount:      1,
		}
		if err := cat.UpsertSnapshot(m, true); err != nil {
			t.Fatalf("UpsertSnapshot(%s): %v", id, err)
		}
	}

	// Literal '_', '%', and '\' in host_id plus case differences and newer non-matching hosts.
	upsert("01HOSTPREFIX00000000000001", `host_a%1`, 1*time.Minute)
	upsert("01HOSTPREFIX00000000000002", `host_a%2`, 2*time.Minute)
	upsert("01HOSTPREFIX00000000000003", `hostXa%1`, 3*time.Minute)  // '_' must not match 'X'
	upsert("01HOSTPREFIX00000000000004", `host_aXYZ`, 4*time.Minute) // '%' must not match "XYZ"
	upsert("01HOSTPREFIX00000000000005", `HOST_A%1`, 5*time.Minute)  // case-sensitive like allowsHost
	upsert("01HOSTPREFIX00000000000006", `host\a-1`, 6*time.Minute)
	upsert("01HOSTPREFIX00000000000007", `hosta-1`, 7*time.Minute) // '\' must be literal
	upsert("01HOSTPREFIX00000000000008", `host-other-1`, 8*time.Minute)
	upsert("01HOSTPREFIX00000000000009", `host-other-2`, 9*time.Minute)

	res, err := cat.Find(catalog.FindQuery{HostPrefix: `host_a%`, Limit: 2})
	if err != nil {
		t.Fatalf("Find(HostPrefix=%q): %v", `host_a%`, err)
	}
	if len(res) != 2 || res[0].SnapshotID != "01HOSTPREFIX00000000000002" || res[1].SnapshotID != "01HOSTPREFIX00000000000001" {
		t.Fatalf("Find(HostPrefix=%q, Limit=2) = %+v, want [02, 01]", `host_a%`, res)
	}

	resSlash, err := cat.Find(catalog.FindQuery{HostPrefix: `host\a`, Limit: 5})
	if err != nil {
		t.Fatalf("Find(HostPrefix=%q): %v", `host\a`, err)
	}
	if len(resSlash) != 1 || resSlash[0].SnapshotID != "01HOSTPREFIX00000000000006" {
		t.Fatalf("Find(HostPrefix=%q) = %+v, want [06]", `host\a`, resSlash)
	}
}

func TestConcurrentOpenFreshAndExisting(t *testing.T) {
	const workers = 16

	// 1. Fresh DB race: all workers open a brand-new database simultaneously.
	freshPath := filepath.Join(t.TempDir(), "fresh.db")
	startFresh := make(chan struct{})
	freshErrs := make(chan error, workers)
	var freshWG sync.WaitGroup
	for range workers {
		freshWG.Add(1)
		go func() {
			defer freshWG.Done()
			<-startFresh
			cat, err := catalog.Open(freshPath)
			if err != nil {
				freshErrs <- fmt.Errorf("fresh Open: %w", err)
				return
			}
			if err := cat.Close(); err != nil {
				freshErrs <- fmt.Errorf("fresh Close: %w", err)
			}
		}()
	}
	close(startFresh)
	freshWG.Wait()
	close(freshErrs)
	for err := range freshErrs {
		t.Errorf("%v", err)
	}

	// 2. Existing DB concurrent open + read while a writer actively updates snapshots and remotes.
	existingPath := filepath.Join(t.TempDir(), "existing.db")
	writerCat, err := catalog.Open(existingPath)
	if err != nil {
		t.Fatalf("Open existing: %v", err)
	}
	defer func() { _ = writerCat.Close() }()

	baseTime := time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC)
	seed := &cas.ManifestV1{
		SchemaVersion:  cas.SchemaVersion,
		SnapshotID:     "01CONCURRENT00000000000000",
		CreatedAt:      baseTime,
		HostID:         "host-1",
		SourcePath:     "/work/seed.txt",
		SourceType:     "file",
		RetentionClass: cas.RetentionWorking,
		ContentHash:    "sha256:" + strings.Repeat("b", 64),
		TotalSize:      42,
		FileCount:      1,
	}
	if err := writerCat.UpsertSnapshot(seed, true); err != nil {
		t.Fatalf("seed UpsertSnapshot: %v", err)
	}

	stopWriter := make(chan struct{})
	writerErr := make(chan error, 1)
	var writerWG sync.WaitGroup
	writerWG.Add(1)
	go func() {
		defer writerWG.Done()
		for i := 0; ; i++ {
			select {
			case <-stopWriter:
				return
			default:
			}
			m := &cas.ManifestV1{
				SchemaVersion:  cas.SchemaVersion,
				SnapshotID:     fmt.Sprintf("01CONCURRENTWR%012d", i),
				CreatedAt:      baseTime.Add(time.Duration(i+1) * time.Second),
				HostID:         "host-1",
				SourcePath:     fmt.Sprintf("/work/file-%d.txt", i),
				SourceType:     "file",
				RetentionClass: cas.RetentionWorking,
				ContentHash:    "sha256:" + strings.Repeat("c", 64),
				TotalSize:      100,
				FileCount:      1,
			}
			if err := writerCat.UpsertSnapshot(m, true); err != nil {
				writerErr <- fmt.Errorf("writer UpsertSnapshot(%d): %w", i, err)
				return
			}
			if err := writerCat.MarkRemote(m.SnapshotID, "google-drive", baseTime.Add(time.Duration(i+1)*time.Second)); err != nil {
				writerErr <- fmt.Errorf("writer MarkRemote(%d): %w", i, err)
				return
			}
		}
	}()

	startReaders := make(chan struct{})
	readErrs := make(chan error, workers*5)
	var readWG sync.WaitGroup
	for w := range workers {
		readWG.Add(1)
		go func(id int) {
			defer readWG.Done()
			<-startReaders
			for iter := range 5 {
				cat, err := catalog.Open(existingPath)
				if err != nil {
					readErrs <- fmt.Errorf("worker %d iter %d Open: %w", id, iter, err)
					return
				}
				if _, err := cat.Stats(); err != nil {
					_ = cat.Close()
					readErrs <- fmt.Errorf("worker %d iter %d Stats: %w", id, iter, err)
					return
				}
				if _, err := cat.Find(catalog.FindQuery{Limit: 10}); err != nil {
					_ = cat.Close()
					readErrs <- fmt.Errorf("worker %d iter %d Find: %w", id, iter, err)
					return
				}
				if err := cat.Close(); err != nil {
					readErrs <- fmt.Errorf("worker %d iter %d Close: %w", id, iter, err)
					return
				}
			}
		}(w)
	}
	close(startReaders)
	readWG.Wait()
	close(stopWriter)
	writerWG.Wait()
	close(readErrs)
	close(writerErr)

	for err := range writerErr {
		t.Errorf("%v", err)
	}
	for err := range readErrs {
		t.Errorf("%v", err)
	}
}

func TestConcurrentOpenCloseChurn(t *testing.T) {
	const (
		writers    = 8
		readers    = 8
		iterations = 10
	)
	dbPath := filepath.Join(t.TempDir(), "churn.db")
	baseTime := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)

	start := make(chan struct{})
	errCh := make(chan error, writers*iterations+readers*iterations)
	var wg sync.WaitGroup

	for w := range writers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			for i := range iterations {
				cat, err := catalog.Open(dbPath)
				if err != nil {
					errCh <- fmt.Errorf("writer %d iter %d Open: %w", id, i, err)
					return
				}
				m := &cas.ManifestV1{
					SchemaVersion:  cas.SchemaVersion,
					SnapshotID:     fmt.Sprintf("01CHURN%04d%015d", id, i),
					CreatedAt:      baseTime.Add(time.Duration(id*100+i) * time.Second),
					HostID:         "host-churn",
					SourcePath:     fmt.Sprintf("/work/w-%d-%d.txt", id, i),
					SourceType:     "file",
					RetentionClass: cas.RetentionWorking,
					ContentHash:    "sha256:" + strings.Repeat("d", 64),
					TotalSize:      128,
					FileCount:      1,
				}
				if err := cat.UpsertSnapshot(m, true); err != nil {
					_ = cat.Close()
					errCh <- fmt.Errorf("writer %d iter %d UpsertSnapshot: %w", id, i, err)
					return
				}
				if err := cat.Close(); err != nil {
					errCh <- fmt.Errorf("writer %d iter %d Close: %w", id, i, err)
					return
				}
			}
		}(w)
	}

	for r := range readers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			for i := range iterations {
				cat, err := catalog.Open(dbPath)
				if err != nil {
					errCh <- fmt.Errorf("reader %d iter %d Open: %w", id, i, err)
					return
				}
				if _, err := cat.Stats(); err != nil {
					_ = cat.Close()
					errCh <- fmt.Errorf("reader %d iter %d Stats: %w", id, i, err)
					return
				}
				if _, err := cat.Find(catalog.FindQuery{Limit: 10}); err != nil {
					_ = cat.Close()
					errCh <- fmt.Errorf("reader %d iter %d Find: %w", id, i, err)
					return
				}
				if err := cat.Close(); err != nil {
					errCh <- fmt.Errorf("reader %d iter %d Close: %w", id, i, err)
					return
				}
			}
		}(r)
	}

	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("%v", err)
	}
}
