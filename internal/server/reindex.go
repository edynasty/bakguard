package server

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/store"
)

// Reindex scans all manifests in DataDir and rebuilds the SQLite FTS5 index.
// In opaque-relay mode, it returns ErrOpaqueMode without modifying disk.
func (s *Server) Reindex(ctx context.Context) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	repo := s.currentRepo()
	if !s.indexed || repo == nil || s.catalog == nil {
		return 0, ErrOpaqueMode
	}

	s.reindexMu.Lock()
	defer s.reindexMu.Unlock()

	mKeys, err := repo.ListManifestKeys(ctx)
	if err != nil {
		return 0, fmt.Errorf("reindex: list manifests: %w", err)
	}
	slices.SortFunc(mKeys, func(a, b store.ObjectInfo) int {
		return strings.Compare(a.Key, b.Key)
	})

	seen := make(map[string]struct{}, len(mKeys))
	count := 0
	for _, mk := range mKeys {
		if err := ctx.Err(); err != nil {
			return count, err
		}
		m, err := repo.GetManifestByKey(ctx, mk.Key)
		if err != nil {
			return count, fmt.Errorf("reindex: load manifest %s: %w", mk.Key, err)
		}
		if err := s.catalog.UpsertSnapshot(m, true); err != nil {
			return count, fmt.Errorf("reindex: upsert snapshot %s: %w", m.SnapshotID, err)
		}
		seen[m.SnapshotID] = struct{}{}
		count++
	}

	existing, err := s.catalog.Find(catalog.FindQuery{})
	if err != nil {
		return count, fmt.Errorf("reindex: list existing catalog rows: %w", err)
	}
	for _, row := range existing {
		if _, ok := seen[row.SnapshotID]; !ok {
			if err := s.catalog.DeleteSnapshot(row.SnapshotID); err != nil {
				return count, fmt.Errorf("reindex: delete stale snapshot %s: %w", row.SnapshotID, err)
			}
		}
	}

	return count, nil
}
