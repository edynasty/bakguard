package snapshot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/store"
)

const (
	defaultLocalGraceWindow  = 1 * time.Hour
	defaultRemoteGraceWindow = 24 * time.Hour
)

// VerifySnapshotResult reports verification details for one snapshot.
type VerifySnapshotResult struct {
	SnapshotID string   `json:"snapshot_id"`
	OK         bool     `json:"ok"`
	BlobCount  int      `json:"blob_count"`
	Errors     []string `json:"errors,omitempty"`
}

// VerifyResult summarizes blob and manifest verification across one or all snapshots.
type VerifyResult struct {
	CheckedSnapshots int                    `json:"checked_snapshots"`
	VerifiedBlobs    int                    `json:"verified_blobs"`
	FailedSnapshots  int                    `json:"failed_snapshots"`
	Snapshots        []VerifySnapshotResult `json:"snapshots"`
}

// Verify checks manifest readability and streams every referenced blob through
// Repo.GetBlob (verifying BKG1 AEAD authentication and plaintext SHA-256).
// When snapshotID is empty, all manifests stored in e.Repo are verified.
func (e *Engine) Verify(ctx context.Context, snapshotID string) (*VerifyResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e == nil || e.Repo == nil {
		return nil, errors.New("snapshot verify: nil repository")
	}

	res := &VerifyResult{}
	blobCache := make(map[string]error)

	verifyManifest := func(m *cas.ManifestV1) VerifySnapshotResult {
		sr := VerifySnapshotResult{
			SnapshotID: m.SnapshotID,
			OK:         true,
		}
		for _, entry := range m.Entries {
			if entry.IsSymlink {
				continue
			}
			sr.BlobCount++
			err, cached := blobCache[entry.SHA256]
			if !cached {
				err = e.Repo.GetBlob(ctx, entry.SHA256, io.Discard)
				blobCache[entry.SHA256] = err
				if err == nil {
					res.VerifiedBlobs++
				}
			}
			if err != nil {
				sr.OK = false
				sr.Errors = append(sr.Errors, fmt.Sprintf("%s (%s): %v", entry.RelPath, entry.SHA256, err))
			}
		}
		return sr
	}

	if strings.TrimSpace(snapshotID) != "" {
		m, hasLocal, err := e.resolveManifest(ctx, snapshotID)
		if err != nil {
			return nil, fmt.Errorf("snapshot verify: %w", err)
		}
		if !hasLocal {
			return nil, fmt.Errorf("snapshot verify: snapshot %q is remote-only (no local blobs)", snapshotID)
		}
		res.CheckedSnapshots = 1
		sr := verifyManifest(m)
		if !sr.OK {
			res.FailedSnapshots = 1
		}
		res.Snapshots = []VerifySnapshotResult{sr}
		if res.FailedSnapshots > 0 {
			return res, fmt.Errorf("snapshot verify failed for %q", snapshotID)
		}
		return res, nil
	}

	mKeys, err := e.Repo.ListManifestKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("snapshot verify: list manifests: %w", err)
	}
	slices.SortFunc(mKeys, func(a, b store.ObjectInfo) int {
		return strings.Compare(a.Key, b.Key)
	})

	for _, mk := range mKeys {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res.CheckedSnapshots++
		m, err := e.Repo.GetManifestByKey(ctx, mk.Key)
		if err != nil {
			res.FailedSnapshots++
			res.Snapshots = append(res.Snapshots, VerifySnapshotResult{
				SnapshotID: strings.TrimSuffix(path.Base(mk.Key), ".json"),
				OK:         false,
				Errors:     []string{fmt.Sprintf("read manifest %s: %v", mk.Key, err)},
			})
			continue
		}
		sr := verifyManifest(m)
		if !sr.OK {
			res.FailedSnapshots++
		}
		res.Snapshots = append(res.Snapshots, sr)
	}

	if res.FailedSnapshots > 0 {
		return res, fmt.Errorf("snapshot verify: %d snapshot(s) failed verification", res.FailedSnapshots)
	}
	return res, nil
}

// PruneOptions configures expired or explicit snapshot manifest removal.
type PruneOptions struct {
	SnapshotIDs        []string
	Now                time.Time
	RetentionOverrides map[cas.RetentionClass]time.Duration
	DryRun             bool
}

// PruneResult summarizes snapshot manifests removed (or previewed in DryRun).
type PruneResult struct {
	DryRun         bool     `json:"dry_run"`
	PrunedIDs      []string `json:"pruned_ids,omitempty"`
	SkippedMissing []string `json:"skipped_missing,omitempty"`
}

// Prune deletes expired or explicitly named snapshot manifests from Repo and Catalog.
func (e *Engine) Prune(ctx context.Context, opts PruneOptions) (*PruneResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e == nil || (e.Repo == nil && e.Catalog == nil) {
		return nil, errors.New("snapshot prune: nil repository and catalog")
	}

	now := opts.Now.UTC()
	if now.IsZero() {
		now = e.now()
	}

	res := &PruneResult{DryRun: opts.DryRun}

	if len(opts.SnapshotIDs) > 0 {
		for _, id := range opts.SnapshotIDs {
			m, _, err := e.resolveManifest(ctx, id)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) || errors.Is(err, catalog.ErrNotFound) {
					res.SkippedMissing = append(res.SkippedMissing, id)
					continue
				}
				return nil, fmt.Errorf("snapshot prune %q: %w", id, err)
			}
			if !opts.DryRun {
				if err := e.deleteSnapshotRecord(ctx, m.HostID, m.SnapshotID); err != nil {
					return nil, fmt.Errorf("snapshot prune %q: %w", id, err)
				}
			}
			res.PrunedIDs = append(res.PrunedIDs, m.SnapshotID)
		}
		return res, nil
	}

	type targetSnap struct {
		hostID     string
		snapshotID string
	}
	var toPrune []targetSnap
	seenIDs := make(map[string]struct{})

	if e.Repo != nil {
		mKeys, err := e.Repo.ListManifestKeys(ctx)
		if err != nil {
			return nil, fmt.Errorf("snapshot prune: list manifests: %w", err)
		}
		for _, mk := range mKeys {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			m, err := e.Repo.GetManifestByKey(ctx, mk.Key)
			if err != nil {
				return nil, fmt.Errorf("snapshot prune: read manifest %s: %w", mk.Key, err)
			}
			seenIDs[m.SnapshotID] = struct{}{}
			if isManifestExpired(m.CreatedAt, m.RetentionClass, m.ExpiresAt, opts.RetentionOverrides, now) {
				toPrune = append(toPrune, targetSnap{hostID: m.HostID, snapshotID: m.SnapshotID})
			}
		}
	}

	if e.Catalog != nil {
		sums, err := e.Catalog.Find(catalog.FindQuery{})
		if err != nil {
			return nil, fmt.Errorf("snapshot prune: query catalog: %w", err)
		}
		for _, s := range sums {
			if _, ok := seenIDs[s.SnapshotID]; ok {
				continue
			}
			if isManifestExpired(s.CreatedAt, s.RetentionClass, s.ExpiresAt, opts.RetentionOverrides, now) {
				toPrune = append(toPrune, targetSnap{hostID: s.HostID, snapshotID: s.SnapshotID})
			}
		}
	}

	slices.SortFunc(toPrune, func(a, b targetSnap) int {
		return strings.Compare(a.snapshotID, b.snapshotID)
	})

	for _, t := range toPrune {
		if !opts.DryRun {
			if err := e.deleteSnapshotRecord(ctx, t.hostID, t.snapshotID); err != nil {
				return nil, fmt.Errorf("snapshot prune %q: %w", t.snapshotID, err)
			}
		}
		res.PrunedIDs = append(res.PrunedIDs, t.snapshotID)
	}
	return res, nil
}

func (e *Engine) deleteSnapshotRecord(ctx context.Context, hostID, snapshotID string) error {
	if e.Repo != nil && hostID != "" {
		if err := e.Repo.DeleteManifest(ctx, hostID, snapshotID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	if e.Catalog != nil {
		if err := e.Catalog.DeleteSnapshot(snapshotID); err != nil {
			return err
		}
	}
	return nil
}

func isManifestExpired(createdAt time.Time, class cas.RetentionClass, expiresAt *time.Time, overrides map[cas.RetentionClass]time.Duration, now time.Time) bool {
	if ttl, ok := overrides[class]; ok {
		if ttl <= 0 {
			return false
		}
		exp := createdAt.Add(ttl)
		return !now.Before(exp)
	}
	if expiresAt == nil {
		return false
	}
	return !now.Before(*expiresAt)
}

// GCOptions configures unreferenced blob garbage collection.
type GCOptions struct {
	GraceWindow     time.Duration
	LockTTL         time.Duration
	ForceSingleHost bool
	DryRun          bool
	Now             time.Time
}

// GCResult summarizes garbage collection findings and reclaimed blobs.
type GCResult struct {
	DryRun         bool     `json:"dry_run"`
	LiveBlobs      int      `json:"live_blobs"`
	DeletedBlobs   []string `json:"deleted_blobs,omitempty"`
	SkippedGrace   []string `json:"skipped_grace,omitempty"`
	ReclaimedBytes int64    `json:"reclaimed_bytes"`
}

// GC acquires a repository GC lock, computes live blobs across ALL manifests in Repo,
// respects the grace window, and removes unreferenced aged blobs.
func (e *Engine) GC(ctx context.Context, opts GCOptions) (*GCResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e == nil || e.Repo == nil {
		return nil, errors.New("snapshot gc: nil repository")
	}

	now := opts.Now.UTC()
	if now.IsZero() {
		now = e.now()
	}

	grace := opts.GraceWindow
	if grace == 0 {
		switch e.Repo.Store().Type() {
		case "local", "server":
			grace = defaultLocalGraceWindow
		default:
			grace = defaultRemoteGraceWindow
		}
	} else if grace < 0 {
		grace = 0
	}

	if !opts.DryRun {
		lease, err := e.Repo.AcquireGCLock(ctx, e.hostID(), opts.LockTTL, opts.ForceSingleHost)
		if err != nil {
			return nil, fmt.Errorf("snapshot gc: %w", err)
		}
		defer func() {
			_ = lease.Release(context.Background())
		}()
	}

	// Authoritative reference scan reads ALL manifests from Repo, never trusting local Catalog alone.
	mKeys, err := e.Repo.ListManifestKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("snapshot gc: list manifests: %w", err)
	}
	liveSet := make(map[string]struct{})
	for _, mk := range mKeys {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m, err := e.Repo.GetManifestByKey(ctx, mk.Key)
		if err != nil {
			return nil, fmt.Errorf("snapshot gc: aborting, unreadable manifest %s: %w", mk.Key, err)
		}
		for _, entry := range m.Entries {
			if !entry.IsSymlink && cas.IsValidSHA256Hex(entry.SHA256) {
				liveSet[entry.SHA256] = struct{}{}
			}
		}
	}

	blobObjs, err := e.Repo.ListBlobKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("snapshot gc: list blobs: %w", err)
	}

	res := &GCResult{
		DryRun:    opts.DryRun,
		LiveBlobs: len(liveSet),
	}

	for _, obj := range blobObjs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		shaHex := path.Base(obj.Key)
		if !cas.IsValidSHA256Hex(shaHex) {
			continue
		}
		if _, live := liveSet[shaHex]; live {
			continue
		}

		if grace > 0 {
			modTime := obj.ModTime
			if modTime.IsZero() {
				statInfo, statErr := e.Repo.Store().Stat(ctx, obj.Key)
				if statErr != nil {
					if errors.Is(statErr, store.ErrNotFound) {
						continue
					}
					if ctx.Err() != nil {
						return nil, ctx.Err()
					}
					res.SkippedGrace = append(res.SkippedGrace, shaHex)
					continue
				}
				modTime = statInfo.ModTime
			}
			if modTime.IsZero() || now.Sub(modTime) < grace {
				res.SkippedGrace = append(res.SkippedGrace, shaHex)
				continue
			}
		}

		if !opts.DryRun {
			if err := e.Repo.DeleteBlob(ctx, shaHex); err != nil && !errors.Is(err, store.ErrNotFound) {
				return nil, fmt.Errorf("snapshot gc: delete blob %s: %w", shaHex, err)
			}
		}
		res.DeletedBlobs = append(res.DeletedBlobs, shaHex)
		if obj.Size > 0 {
			res.ReclaimedBytes += obj.Size
		}
	}

	slices.Sort(res.DeletedBlobs)
	slices.Sort(res.SkippedGrace)
	return res, nil
}
