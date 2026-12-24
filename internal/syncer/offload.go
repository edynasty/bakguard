package syncer

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/store"
)

// OffloadReport summarizes local snapshots transitioned to cloud-only storage after
// verified remote synchronization.
type OffloadReport struct {
	OffloadedIDs   []string `json:"offloaded_ids,omitempty"`
	ReclaimedBytes int64    `json:"reclaimed_bytes,omitempty"`
}

// OffloadSyncedLocal deletes local manifests (and invokes gcFn to reclaim unreferenced local blobs)
// for snapshots whose effective routing policy is cloud-only (PrimaryTarget != "local" && !KeepLocalCopy)
// AND whose primary target plus every non-blocked replica are already verified in catalog snapshot_remotes.
// gcFn is injected to avoid an import cycle with internal/snapshot.
func OffloadSyncedLocal(
	ctx context.Context,
	cfg *config.Config,
	localRepo *cas.Repo,
	cat *catalog.Catalog,
	gcFn func(context.Context) (int64, error),
) (*OffloadReport, error) {
	report := &OffloadReport{}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if cfg == nil || localRepo == nil || cat == nil {
		return report, nil
	}

	mKeys, err := localRepo.ListManifestKeys(ctx)
	if err != nil {
		return report, fmt.Errorf("syncer offload: list local manifests: %w", err)
	}

	for _, mk := range mKeys {
		if err := ctx.Err(); err != nil {
			slices.Sort(report.OffloadedIDs)
			return report, err
		}
		m, err := localRepo.GetManifestByKey(ctx, mk.Key)
		if err != nil {
			slices.Sort(report.OffloadedIDs)
			return report, fmt.Errorf("syncer offload: read manifest %s: %w", mk.Key, err)
		}

		_, hasLocal, remotes, getErr := cat.GetSnapshot(m.SnapshotID)
		if errors.Is(getErr, catalog.ErrNotFound) {
			continue
		}
		if getErr != nil {
			slices.Sort(report.OffloadedIDs)
			return report, fmt.Errorf("syncer offload: lookup snapshot %s: %w", m.SnapshotID, getErr)
		}
		if !hasLocal {
			continue
		}

		dec := cfg.ResolveRoute(config.RouteInput{
			Path:           m.SourcePath,
			ProjectName:    m.ProjectName,
			RetentionClass: string(m.RetentionClass),
			Sensitive:      m.Sensitive,
		})
		if dec.PrimaryTarget == "local" || dec.KeepLocalCopy {
			continue
		}
		if !slices.Contains(remotes, dec.PrimaryTarget) {
			continue
		}

		allReplicasSynced := true
		for _, repName := range dec.ReplicateTo {
			repCfg, ok := cfg.GetRemote(repName)
			if !ok {
				continue
			}
			// Skip replicas blocked by the sensitive-plaintext guard so they do not strand offload forever.
			if m.Sensitive && !repCfg.Encrypt && !(repCfg.Type == "server" && repCfg.TrustPrivate) {
				continue
			}
			if !slices.Contains(remotes, repName) {
				allReplicasSynced = false
				break
			}
		}
		if !allReplicasSynced {
			continue
		}

		if delErr := localRepo.DeleteManifest(ctx, m.HostID, m.SnapshotID); delErr != nil && !errors.Is(delErr, store.ErrNotFound) {
			slices.Sort(report.OffloadedIDs)
			return report, fmt.Errorf("syncer offload: delete local manifest %s: %w", m.SnapshotID, delErr)
		}
		if setErr := cat.SetHasLocalBlobs(m.SnapshotID, false); setErr != nil {
			slices.Sort(report.OffloadedIDs)
			return report, fmt.Errorf("syncer offload: mark remote-only %s: %w", m.SnapshotID, setErr)
		}
		report.OffloadedIDs = append(report.OffloadedIDs, m.SnapshotID)
	}

	slices.Sort(report.OffloadedIDs)
	if len(report.OffloadedIDs) > 0 && gcFn != nil {
		reclaimed, gcErr := gcFn(ctx)
		if gcErr != nil {
			return report, fmt.Errorf("syncer offload: gc: %w", gcErr)
		}
		report.ReclaimedBytes = reclaimed
	}
	return report, nil
}
