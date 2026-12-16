package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/spf13/cobra"
)

func newVerifyCmd(app *appContext) *cobra.Command {
	var remoteName string

	cmd := &cobra.Command{
		Use:   "verify [snapshot-id]",
		Short: "Verify manifest readability, BKG1 AEAD tags, and plaintext SHA-256 of stored blobs",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			snapshotID := ""
			if len(args) > 0 {
				snapshotID = strings.TrimSpace(args[0])
			}

			eng, closeFn, err := openTargetEngine(ctx, app, remoteName)
			if err != nil {
				return err
			}
			defer closeFn()

			res, verifyErr := eng.Verify(ctx, snapshotID)
			if res != nil && app.jsonOut {
				if err := writeJSON(cmd.OutOrStdout(), res, app.secrets); err != nil {
					return err
				}
				if verifyErr != nil {
					return &ExitError{Code: ExitCodeError, Err: verifyErr, Printed: true}
				}
				return nil
			}
			if verifyErr != nil {
				return verifyErr
			}
			if !app.quiet {
				writeLine(cmd.OutOrStdout(), app.secrets, "Verified %d snapshot(s), %d unique blob(s) OK", res.CheckedSnapshots, res.VerifiedBlobs)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&remoteName, "remote", "", "verify snapshots stored in a registered remote instead of local vault")
	return cmd
}

func newPruneCmd(app *appContext) *cobra.Command {
	var (
		remoteName string
		dryRun     bool
		classStr   string
		beforeStr  string
		ids        []string
	)

	cmd := &cobra.Command{
		Use:   "prune",
		Short: "Delete expired or explicitly selected snapshot manifests",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			eng, rCfg, closeFn, err := openTargetEngineWithRemoteCfg(ctx, app, remoteName)
			if err != nil {
				return err
			}
			defer closeFn()

			now := time.Now().UTC()
			opts := snapshot.PruneOptions{
				SnapshotIDs: ids,
				Now:         now,
				DryRun:      dryRun,
			}

			if len(rCfg.RetentionOverrides) > 0 {
				overrides := make(map[cas.RetentionClass]time.Duration, len(rCfg.RetentionOverrides))
				for k, v := range rCfg.RetentionOverrides {
					rc, err := cas.ParseRetentionClass(k)
					if err != nil {
						return err
					}
					d, err := parseDurationFlexible(v)
					if err != nil {
						return fmt.Errorf("invalid retention override for %q: %w", k, err)
					}
					overrides[rc] = d
				}
				opts.RetentionOverrides = overrides
			}

			if len(ids) == 0 && (strings.TrimSpace(classStr) != "" || strings.TrimSpace(beforeStr) != "") {
				var filterClass cas.RetentionClass
				if strings.TrimSpace(classStr) != "" {
					filterClass, err = cas.ParseRetentionClass(classStr)
					if err != nil {
						return err
					}
				}
				var beforeTime time.Time
				hasBefore := strings.TrimSpace(beforeStr) != ""
				if hasBefore {
					beforeTime, err = parseTimeFlexible(beforeStr, now)
					if err != nil {
						return fmt.Errorf("invalid --before: %w", err)
					}
				}
				matchedIDs, err := collectFilteredSnapshotIDs(ctx, eng, filterClass, hasBefore, beforeTime, opts.RetentionOverrides, now)
				if err != nil {
					return err
				}
				if len(matchedIDs) == 0 {
					res := &snapshot.PruneResult{DryRun: dryRun}
					return renderPruneResult(cmd, app, res)
				}
				opts.SnapshotIDs = matchedIDs
			}

			res, err := eng.Prune(ctx, opts)
			if err != nil {
				return err
			}
			return renderPruneResult(cmd, app, res)
		},
	}

	f := cmd.Flags()
	f.StringVar(&remoteName, "remote", "", "prune manifests in a registered remote instead of local vault")
	f.BoolVar(&dryRun, "dry-run", false, "preview snapshots that would be pruned without deleting")
	f.StringVar(&classStr, "class", "", "filter pruned snapshots by retention class")
	f.StringVar(&beforeStr, "before", "", "prune snapshots created at/before timestamp or lookback (e.g. 7d, 2026-12-01)")
	f.StringSliceVar(&ids, "id", nil, "explicit snapshot ID(s) to prune")
	return cmd
}

func renderPruneResult(cmd *cobra.Command, app *appContext, res *snapshot.PruneResult) error {
	if app.jsonOut {
		return writeJSON(cmd.OutOrStdout(), res, app.secrets)
	}
	if !app.quiet {
		writeLine(cmd.OutOrStdout(), app.secrets, "Pruned %d snapshot(s) (dry_run=%v)", len(res.PrunedIDs), res.DryRun)
	}
	return nil
}

func newGCCmd(app *appContext) *cobra.Command {
	var (
		remoteName      string
		dryRun          bool
		graceStr        string
		forceSingleHost bool
	)

	cmd := &cobra.Command{
		Use:   "gc",
		Short: "Garbage-collect unreferenced blobs past the safety grace window",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			eng, rCfg, closeFn, err := openTargetEngineWithRemoteCfg(ctx, app, remoteName)
			if err != nil {
				return err
			}
			defer closeFn()

			var graceWindow time.Duration
			if cmd.Flags().Changed("grace") {
				d, err := parseDurationFlexible(graceStr)
				if err != nil {
					return fmt.Errorf("invalid --grace: %w", err)
				}
				if d <= 0 {
					graceWindow = -1 // signal explicit zero grace to Engine.GC
				} else {
					graceWindow = d
				}
			}

			res, err := eng.GC(ctx, snapshot.GCOptions{
				GraceWindow:     graceWindow,
				ForceSingleHost: forceSingleHost || rCfg.ForceSingleHost,
				DryRun:          dryRun,
			})
			if err != nil {
				return err
			}
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), res, app.secrets)
			}
			if !app.quiet {
				writeLine(cmd.OutOrStdout(), app.secrets, "GC complete (dry_run=%v): live_blobs=%d deleted=%d skipped_grace=%d reclaimed_bytes=%d",
					res.DryRun, res.LiveBlobs, len(res.DeletedBlobs), len(res.SkippedGrace), res.ReclaimedBytes)
			}
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&remoteName, "remote", "", "run GC on a registered remote instead of local vault")
	f.BoolVar(&dryRun, "dry-run", false, "preview orphan blobs without deleting")
	f.StringVar(&graceStr, "grace", "", "override minimum blob age grace window (e.g. 1h, 24h, 0)")
	f.BoolVar(&forceSingleHost, "force-single-host", false, "allow GC on desktop sync directory remote when single-host access is guaranteed")
	return cmd
}

func openTargetEngine(ctx context.Context, app *appContext, remoteName string) (*snapshot.Engine, func(), error) {
	eng, _, closeFn, err := openTargetEngineWithRemoteCfg(ctx, app, remoteName)
	return eng, closeFn, err
}

func openTargetEngineWithRemoteCfg(ctx context.Context, app *appContext, remoteName string) (*snapshot.Engine, config.RemoteConfig, func(), error) {
	if strings.TrimSpace(remoteName) == "" {
		_, _, _, _, eng, cleanup, err := openLocalVaultAndCatalog(ctx, app, false)
		if err != nil {
			return nil, config.RemoteConfig{}, func() {}, err
		}
		return eng, config.RemoteConfig{}, cleanup, nil
	}

	cfg, paths, err := app.loadConfigAndPaths()
	if err != nil {
		return nil, config.RemoteConfig{}, func() {}, err
	}
	rCfg, ok := cfg.GetRemote(strings.TrimSpace(remoteName))
	if !ok {
		return nil, config.RemoteConfig{}, func() {}, fmt.Errorf("remote %q is not registered in config allowlist", remoteName)
	}
	remoteRepo, err := openOrInitRemoteRepo(ctx, rCfg, paths, app.secrets, false)
	if err != nil {
		return nil, config.RemoteConfig{}, func() {}, err
	}
	hostID, err := config.LoadOrCreateHostID(paths)
	if err != nil {
		closeStoreIfCloser(remoteRepo.Store())
		return nil, config.RemoteConfig{}, func() {}, err
	}
	eng := &snapshot.Engine{
		Repo:        remoteRepo,
		HostID:      hostID,
		MaxFileSize: cfg.Defaults.MaxFileSize,
	}
	return eng, rCfg, func() { closeStoreIfCloser(remoteRepo.Store()) }, nil
}

func collectFilteredSnapshotIDs(
	ctx context.Context,
	eng *snapshot.Engine,
	filterClass cas.RetentionClass,
	hasBefore bool,
	beforeTime time.Time,
	overrides map[cas.RetentionClass]time.Duration,
	now time.Time,
) ([]string, error) {
	seen := make(map[string]struct{})
	var ids []string

	matches := func(createdAt time.Time, class cas.RetentionClass, expiresAt *time.Time) bool {
		if filterClass != "" && class != filterClass {
			return false
		}
		if hasBefore {
			return !createdAt.After(beforeTime)
		}
		if ttl, ok := overrides[class]; ok {
			if ttl <= 0 {
				return false
			}
			return !now.Before(createdAt.Add(ttl))
		}
		if expiresAt == nil {
			return false
		}
		return !now.Before(*expiresAt)
	}

	if eng.Repo != nil {
		keys, err := eng.Repo.ListManifestKeys(ctx)
		if err != nil {
			return nil, err
		}
		for _, mk := range keys {
			m, err := eng.Repo.GetManifestByKey(ctx, mk.Key)
			if err != nil {
				return nil, err
			}
			seen[m.SnapshotID] = struct{}{}
			if matches(m.CreatedAt, m.RetentionClass, m.ExpiresAt) {
				ids = append(ids, m.SnapshotID)
			}
		}
	}
	if eng.Catalog != nil {
		sums, err := eng.Catalog.Find(catalog.FindQuery{})
		if err != nil {
			return nil, err
		}
		for _, s := range sums {
			if _, ok := seen[s.SnapshotID]; ok {
				continue
			}
			if matches(s.CreatedAt, s.RetentionClass, s.ExpiresAt) {
				ids = append(ids, s.SnapshotID)
			}
		}
	}
	slices.Sort(ids)
	return ids, nil
}
