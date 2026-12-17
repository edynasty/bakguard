package syncer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/store"
)

// ErrSensitivePlaintextBlocked indicates a sensitive snapshot was blocked from being
// pushed to an unencrypted remote.
var ErrSensitivePlaintextBlocked = errors.New("syncer: sensitive snapshot blocked from unencrypted remote")

// PushOptions configures additive push synchronization to a remote repository.
type PushOptions struct {
	SnapshotIDs             []string
	AllowPlaintextSensitive bool
	Now                     time.Time
}

// PullOptions configures additive pull synchronization from a remote repository.
type PullOptions struct {
	SnapshotIDs []string
	IndexOnly   bool
	Now         time.Time
}

// SyncReport summarizes manifests and blobs synchronized in a Push or Pull operation.
type SyncReport struct {
	RemoteName       string   `json:"remote_name"`
	Direction        string   `json:"direction"`
	IndexOnly        bool     `json:"index_only,omitempty"`
	ManifestsSynced  []string `json:"manifests_synced,omitempty"`
	ManifestsSkipped []string `json:"manifests_skipped,omitempty"`
	BlobsTransferred int      `json:"blobs_transferred"`
	BlobsDeduped     int      `json:"blobs_deduped"`
	BytesTransferred int64    `json:"bytes_transferred"`
}

// NamedRepo pairs a human-readable remote name with its opened CAS repository.
type NamedRepo struct {
	Name string
	Repo *cas.Repo
}

// Push performs strictly additive union-merge synchronization of snapshots and their blobs
// from localRepo to remoteRepo, enforcing sensitive-data plaintext guards and verified
// cross-key re-encryption.
func Push(
	ctx context.Context,
	localRepo *cas.Repo,
	cat *catalog.Catalog,
	remoteRepo *cas.Repo,
	remoteCfg config.RemoteConfig,
	opts PushOptions,
) (*SyncReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if localRepo == nil || remoteRepo == nil {
		return nil, errors.New("syncer push: local and remote repositories are required")
	}

	remoteName := strings.TrimSpace(remoteCfg.Name)
	if remoteName == "" {
		remoteName = remoteRepo.Store().Name()
	}
	now := opts.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}

	manifests, err := loadSelectedManifests(ctx, localRepo, opts.SnapshotIDs)
	if err != nil {
		return nil, fmt.Errorf("syncer push: %w", err)
	}

	// Guard sensitive snapshots BEFORE uploading any blobs or manifests.
	for _, m := range manifests {
		if !m.Sensitive {
			continue
		}
		if remoteRepo.Encrypted() || (remoteCfg.Type == "server" && remoteCfg.TrustPrivate) || opts.AllowPlaintextSensitive {
			continue
		}
		return nil, fmt.Errorf(
			"%w: snapshot %s contains sensitive data and remote %q (%s) is unencrypted",
			ErrSensitivePlaintextBlocked, m.SnapshotID, remoteName, remoteCfg.Type,
		)
	}

	report := &SyncReport{
		RemoteName: remoteName,
		Direction:  "push",
	}
	pushedBlobs := make(map[string]struct{})

	// Fast-path for bulk sync: list remote manifests once in a single batched call.
	// In BakGuard CAS, manifests are written strictly AFTER all blobs succeed, so an
	// existing remote manifest proves the snapshot is already present on remote.
	var remoteManifestSet map[string]struct{}
	if len(opts.SnapshotIDs) == 0 && len(manifests) > 0 {
		if rKeys, listErr := remoteRepo.ListManifestKeys(ctx); listErr == nil {
			remoteManifestSet = make(map[string]struct{}, len(rKeys))
			for _, rk := range rKeys {
				remoteManifestSet[rk.Key] = struct{}{}
			}
		}
	}

	for _, m := range manifests {
		if err := ctx.Err(); err != nil {
			return report, err
		}

		mk, err := cas.ManifestKey(m.HostID, m.SnapshotID)
		if err != nil {
			return report, err
		}
		if remoteManifestSet != nil {
			if _, exists := remoteManifestSet[mk]; exists {
				report.ManifestsSkipped = append(report.ManifestsSkipped, m.SnapshotID)
				if cat != nil && remoteName != "" {
					if err := cat.MarkRemote(m.SnapshotID, remoteName, now); err != nil && !errors.Is(err, catalog.ErrNotFound) {
						return report, fmt.Errorf("syncer push mark remote %s: %w", m.SnapshotID, err)
					}
				}
				continue
			}
		}

		for _, entry := range m.Entries {
			if entry.IsSymlink || entry.SHA256 == "" {
				continue
			}
			if _, done := pushedBlobs[entry.SHA256]; done {
				report.BlobsDeduped++
				continue
			}
			exists, err := remoteRepo.HasBlob(ctx, entry.SHA256)
			if err != nil {
				return report, fmt.Errorf("syncer push: check remote blob %s: %w", entry.SHA256, err)
			}
			if exists {
				pushedBlobs[entry.SHA256] = struct{}{}
				report.BlobsDeduped++
				continue
			}

			if err := transferBlob(ctx, localRepo, remoteRepo, entry.SHA256, entry.Size); err != nil {
				return report, fmt.Errorf("syncer push snapshot %s blob %s: %w", m.SnapshotID, entry.SHA256, err)
			}
			pushedBlobs[entry.SHA256] = struct{}{}
			report.BlobsTransferred++
			report.BytesTransferred += entry.Size
		}

		_, statErr := remoteRepo.Store().Stat(ctx, mk)
		switch {
		case statErr == nil:
			report.ManifestsSkipped = append(report.ManifestsSkipped, m.SnapshotID)
		case errors.Is(statErr, store.ErrNotFound):
			if err := remoteRepo.PutManifest(ctx, m); err != nil {
				return report, fmt.Errorf("syncer push manifest %s: %w", m.SnapshotID, err)
			}
			report.ManifestsSynced = append(report.ManifestsSynced, m.SnapshotID)
		default:
			return report, fmt.Errorf("syncer push stat manifest %s: %w", m.SnapshotID, statErr)
		}

		if cat != nil && remoteName != "" {
			if err := cat.MarkRemote(m.SnapshotID, remoteName, now); err != nil && !errors.Is(err, catalog.ErrNotFound) {
				return report, fmt.Errorf("syncer push mark remote %s: %w", m.SnapshotID, err)
			}
		}
	}
	return report, nil
}

// Pull performs strictly additive pull synchronization from remoteRepo into localRepo
// and/or cat. When opts.IndexOnly is true, manifests are indexed into cat with
// has_local_blobs reflecting local blob availability without downloading blobs.
func Pull(
	ctx context.Context,
	localRepo *cas.Repo,
	cat *catalog.Catalog,
	remoteRepo *cas.Repo,
	remoteCfg config.RemoteConfig,
	opts PullOptions,
) (*SyncReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if remoteRepo == nil {
		return nil, errors.New("syncer pull: nil remote repository")
	}
	if opts.IndexOnly && cat == nil {
		return nil, errors.New("syncer pull: catalog is required for IndexOnly")
	}
	if !opts.IndexOnly && localRepo == nil {
		return nil, errors.New("syncer pull: localRepo is required when IndexOnly is false")
	}

	remoteName := strings.TrimSpace(remoteCfg.Name)
	if remoteName == "" {
		remoteName = remoteRepo.Store().Name()
	}
	now := opts.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}

	report := &SyncReport{
		RemoteName: remoteName,
		Direction:  "pull",
		IndexOnly:  opts.IndexOnly,
	}

	// Fast-path for bulk IndexOnly pulls: list remote manifest keys once and only download
	// manifest JSON for snapshot IDs that are not yet indexed in the local SQLite catalog.
	if opts.IndexOnly && len(opts.SnapshotIDs) == 0 {
		mKeys, listErr := remoteRepo.ListManifestKeys(ctx)
		if listErr != nil {
			return nil, fmt.Errorf("syncer pull: list manifests: %w", listErr)
		}
		slices.SortFunc(mKeys, func(a, b store.ObjectInfo) int {
			return strings.Compare(a.Key, b.Key)
		})
		for _, mk := range mKeys {
			if err := ctx.Err(); err != nil {
				return report, err
			}
			snapID := strings.TrimSuffix(path.Base(mk.Key), ".json")
			_, _, prevRemotes, getErr := cat.GetSnapshot(snapID)
			switch {
			case getErr == nil:
				report.ManifestsSkipped = append(report.ManifestsSkipped, snapID)
				if remoteName != "" && !slices.Contains(prevRemotes, remoteName) {
					if err := cat.MarkRemote(snapID, remoteName, now); err != nil {
						return report, fmt.Errorf("syncer pull mark remote %s: %w", snapID, err)
					}
				}
			case errors.Is(getErr, catalog.ErrNotFound):
				m, err := remoteRepo.GetManifestByKey(ctx, mk.Key)
				if err != nil {
					return report, fmt.Errorf("syncer pull read manifest %s: %w", mk.Key, err)
				}
				hasLocal, err := allBlobsLocal(ctx, localRepo, m)
				if err != nil {
					return report, fmt.Errorf("syncer pull index %s: %w", m.SnapshotID, err)
				}
				if err := cat.UpsertSnapshot(m, hasLocal); err != nil {
					return report, fmt.Errorf("syncer pull insert index %s: %w", m.SnapshotID, err)
				}
				report.ManifestsSynced = append(report.ManifestsSynced, m.SnapshotID)
				if remoteName != "" {
					if err := cat.MarkRemote(m.SnapshotID, remoteName, now); err != nil {
						return report, fmt.Errorf("syncer pull mark remote %s: %w", m.SnapshotID, err)
					}
				}
			default:
				return report, fmt.Errorf("syncer pull lookup index %s: %w", snapID, getErr)
			}
		}
		return report, nil
	}

	manifests, err := loadSelectedManifests(ctx, remoteRepo, opts.SnapshotIDs)
	if err != nil {
		return nil, fmt.Errorf("syncer pull: %w", err)
	}

	if opts.IndexOnly {
		for _, m := range manifests {
			if err := ctx.Err(); err != nil {
				return report, err
			}
			hasLocal, err := allBlobsLocal(ctx, localRepo, m)
			if err != nil {
				return report, fmt.Errorf("syncer pull index %s: %w", m.SnapshotID, err)
			}
			_, prevHasLocal, _, getErr := cat.GetSnapshot(m.SnapshotID)
			switch {
			case getErr == nil:
				if prevHasLocal && !hasLocal {
					hasLocal = true
				}
				if err := cat.UpsertSnapshot(m, hasLocal); err != nil {
					return report, fmt.Errorf("syncer pull update index %s: %w", m.SnapshotID, err)
				}
				report.ManifestsSkipped = append(report.ManifestsSkipped, m.SnapshotID)
			case errors.Is(getErr, catalog.ErrNotFound):
				if err := cat.UpsertSnapshot(m, hasLocal); err != nil {
					return report, fmt.Errorf("syncer pull insert index %s: %w", m.SnapshotID, err)
				}
				report.ManifestsSynced = append(report.ManifestsSynced, m.SnapshotID)
			default:
				return report, fmt.Errorf("syncer pull lookup index %s: %w", m.SnapshotID, getErr)
			}
			if remoteName != "" {
				if err := cat.MarkRemote(m.SnapshotID, remoteName, now); err != nil {
					return report, fmt.Errorf("syncer pull mark remote %s: %w", m.SnapshotID, err)
				}
			}
		}
		return report, nil
	}

	pulledBlobs := make(map[string]struct{})
	for _, m := range manifests {
		if err := ctx.Err(); err != nil {
			return report, err
		}

		for _, entry := range m.Entries {
			if entry.IsSymlink || entry.SHA256 == "" {
				continue
			}
			if _, done := pulledBlobs[entry.SHA256]; done {
				report.BlobsDeduped++
				continue
			}
			exists, err := localRepo.HasBlob(ctx, entry.SHA256)
			if err != nil {
				return report, fmt.Errorf("syncer pull check local blob %s: %w", entry.SHA256, err)
			}
			if exists {
				pulledBlobs[entry.SHA256] = struct{}{}
				report.BlobsDeduped++
				continue
			}

			if err := transferBlob(ctx, remoteRepo, localRepo, entry.SHA256, entry.Size); err != nil {
				return report, fmt.Errorf("syncer pull snapshot %s blob %s: %w", m.SnapshotID, entry.SHA256, err)
			}
			pulledBlobs[entry.SHA256] = struct{}{}
			report.BlobsTransferred++
			report.BytesTransferred += entry.Size
		}

		mk, err := cas.ManifestKey(m.HostID, m.SnapshotID)
		if err != nil {
			return report, err
		}
		_, statErr := localRepo.Store().Stat(ctx, mk)
		switch {
		case statErr == nil:
			report.ManifestsSkipped = append(report.ManifestsSkipped, m.SnapshotID)
		case errors.Is(statErr, store.ErrNotFound):
			if err := localRepo.PutManifest(ctx, m); err != nil {
				return report, fmt.Errorf("syncer pull put manifest %s: %w", m.SnapshotID, err)
			}
			report.ManifestsSynced = append(report.ManifestsSynced, m.SnapshotID)
		default:
			return report, fmt.Errorf("syncer pull stat local manifest %s: %w", m.SnapshotID, statErr)
		}

		if cat != nil {
			if err := cat.UpsertSnapshot(m, true); err != nil {
				return report, fmt.Errorf("syncer pull upsert catalog %s: %w", m.SnapshotID, err)
			}
			if remoteName != "" {
				if err := cat.MarkRemote(m.SnapshotID, remoteName, now); err != nil {
					return report, fmt.Errorf("syncer pull mark remote %s: %w", m.SnapshotID, err)
				}
			}
		}
	}
	return report, nil
}

// FetchBlobFromRemotes tries each repository in repos in priority order, returning
// the first verified blob stream copied into dst, or an aggregated error if none succeeds.
func FetchBlobFromRemotes(ctx context.Context, snapshotID, sha256Hex string, dst io.Writer, repos []NamedRepo) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if dst == nil {
		return errors.New("syncer fetch blob: nil destination writer")
	}
	if !cas.IsValidSHA256Hex(sha256Hex) {
		return fmt.Errorf("syncer fetch blob: invalid sha256 %q", sha256Hex)
	}
	if len(repos) == 0 {
		return fmt.Errorf("syncer fetch blob %s (snapshot %s): no remotes configured", sha256Hex, snapshotID)
	}

	var errs []error
	for _, nr := range repos {
		if err := ctx.Err(); err != nil {
			return err
		}
		if nr.Repo == nil {
			continue
		}
		has, err := nr.Repo.HasBlob(ctx, sha256Hex)
		if err != nil {
			errs = append(errs, fmt.Errorf("remote %q stat %s: %w", nr.Name, sha256Hex, err))
			continue
		}
		if !has {
			errs = append(errs, fmt.Errorf("remote %q: blob %s %w", nr.Name, sha256Hex, store.ErrNotFound))
			continue
		}

		// Spool verified decode into a temp file before writing dst so a corrupted remote
		// cannot leave partial dirty bytes in dst before falling back to the next remote.
		tmp, err := os.CreateTemp("", "bakguard-remote-fetch-*")
		if err != nil {
			return fmt.Errorf("syncer fetch blob: create temp: %w", err)
		}
		tmpPath := tmp.Name()
		err = nr.Repo.GetBlob(ctx, sha256Hex, tmp)
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
			errs = append(errs, fmt.Errorf("remote %q get %s: %w", nr.Name, sha256Hex, err))
			continue
		}
		if _, seekErr := tmp.Seek(0, io.SeekStart); seekErr != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
			return fmt.Errorf("syncer fetch blob: rewind temp: %w", seekErr)
		}
		_, copyErr := io.Copy(dst, tmp)
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		if copyErr != nil {
			return fmt.Errorf("syncer fetch blob: copy verified bytes: %w", copyErr)
		}
		return nil
	}

	return fmt.Errorf("syncer fetch blob %s (snapshot %s) failed: %w", sha256Hex, snapshotID, errors.Join(errs...))
}

func transferBlob(ctx context.Context, src, dst *cas.Repo, sha256Hex string, size int64) error {
	// Same-key fast path when both repositories share identical encryption state and KeyID.
	if src.Encrypted() == dst.Encrypted() && src.KeyID() == dst.KeyID() {
		return src.CopyRawBlob(ctx, dst, sha256Hex)
	}

	// Cross-key path (Review Focus #3): decode and verify plaintext SHA-256 completely
	// BEFORE calling dst.PutBlob, preventing corrupted source blobs from ever being uploaded.
	tmp, err := os.CreateTemp("", "bakguard-reencrypt-*")
	if err != nil {
		return fmt.Errorf("create temp spool file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()

	if err := src.GetBlob(ctx, sha256Hex, tmp); err != nil {
		return fmt.Errorf("verify source blob: %w", err)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind verified temp blob: %w", err)
	}
	gotHex, _, err := dst.PutBlob(ctx, tmp, size)
	if err != nil {
		return fmt.Errorf("upload re-encoded blob: %w", err)
	}
	if gotHex != sha256Hex {
		return fmt.Errorf("%w: uploaded digest %s != expected %s", cas.ErrBlobChecksumMismatch, gotHex, sha256Hex)
	}
	return nil
}

func loadSelectedManifests(ctx context.Context, repo *cas.Repo, filterIDs []string) ([]*cas.ManifestV1, error) {
	mKeys, err := repo.ListManifestKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("list manifests: %w", err)
	}
	slices.SortFunc(mKeys, func(a, b store.ObjectInfo) int {
		return strings.Compare(a.Key, b.Key)
	})

	var want map[string]struct{}
	if len(filterIDs) > 0 {
		want = make(map[string]struct{}, len(filterIDs))
		for _, id := range filterIDs {
			trimmed := strings.TrimSpace(id)
			if trimmed != "" {
				want[trimmed] = struct{}{}
			}
		}
	}

	var manifests []*cas.ManifestV1
	matched := make(map[string]struct{})
	for _, mk := range mKeys {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if want != nil {
			id := strings.TrimSuffix(path.Base(mk.Key), ".json")
			if _, ok := want[id]; !ok {
				continue
			}
		}
		m, err := repo.GetManifestByKey(ctx, mk.Key)
		if err != nil {
			return nil, fmt.Errorf("read manifest %s: %w", mk.Key, err)
		}
		if want != nil {
			if _, ok := want[m.SnapshotID]; !ok {
				continue
			}
			matched[m.SnapshotID] = struct{}{}
		}
		manifests = append(manifests, m)
	}

	if want != nil && len(matched) != len(want) {
		var missing []string
		for id := range want {
			if _, ok := matched[id]; !ok {
				missing = append(missing, id)
			}
		}
		slices.Sort(missing)
		return nil, fmt.Errorf("requested snapshot(s) not found in source repository: %s", strings.Join(missing, ", "))
	}
	return manifests, nil
}

func allBlobsLocal(ctx context.Context, localRepo *cas.Repo, m *cas.ManifestV1) (bool, error) {
	if localRepo == nil {
		return false, nil
	}
	for _, entry := range m.Entries {
		if entry.IsSymlink || entry.SHA256 == "" {
			continue
		}
		has, err := localRepo.HasBlob(ctx, entry.SHA256)
		if err != nil {
			return false, err
		}
		if !has {
			return false, nil
		}
	}
	return true, nil
}
