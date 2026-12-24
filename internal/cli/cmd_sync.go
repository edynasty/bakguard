package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/syncer"
	"github.com/spf13/cobra"
)

func newSyncCmd(app *appContext) *cobra.Command {
	var (
		remoteName              string
		syncAll                 bool
		pullIndex               bool
		snapshotIDs             []string
		allowPlaintextSensitive bool
		concurrencyFlag         int
	)

	cmd := &cobra.Command{
		Use:   "sync [push|pull]",
		Short: "Synchronize snapshots additively between local vault and registered remotes",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			direction := "push"
			if len(args) > 0 {
				direction = strings.ToLower(strings.TrimSpace(args[0]))
			} else if pullIndex {
				direction = "pull"
			}
			if direction != "push" && direction != "pull" {
				return fmt.Errorf("invalid sync direction %q (expected push or pull)", direction)
			}
			if direction == "push" && pullIndex {
				return errors.New("--pull-index can only be used with `sync pull` or `sync --pull-index`")
			}
			if allowPlaintextSensitive && config.IsAgentMode(app.resolveActor(cmd)) {
				return errors.New("--allow-plaintext-sensitive is forbidden in agent mode")
			}

			ctx := cmd.Context()
			cfg, paths, localRepo, cat, _, cleanup, err := openLocalVaultAndCatalog(ctx, app, false)
			if err != nil {
				return err
			}
			defer cleanup()

			targets, err := selectSyncTargets(cfg, remoteName, syncAll)
			if err != nil {
				return err
			}

			reports := make([]*syncer.SyncReport, 0, len(targets))
			for _, rCfg := range targets {
				remoteRepo, err := openOrInitRemoteRepo(ctx, rCfg, paths, app.secrets, direction == "push")
				if err != nil {
					return err
				}

				var rep *syncer.SyncReport
				var syncErr error
				if direction == "push" {
					conc := cfg.EffectiveDaemonConcurrency()
					if cmd.Flags().Changed("concurrency") && concurrencyFlag > 0 {
						conc = concurrencyFlag
					}
					rep, syncErr = syncer.Push(ctx, localRepo, cat, remoteRepo, rCfg, syncer.PushOptions{
						SnapshotIDs:             snapshotIDs,
						AllowPlaintextSensitive: allowPlaintextSensitive,
						Concurrency:             conc,
					})
				} else {
					rep, syncErr = syncer.Pull(ctx, localRepo, cat, remoteRepo, rCfg, syncer.PullOptions{
						SnapshotIDs: snapshotIDs,
						IndexOnly:   pullIndex,
					})
				}
				closeStoreIfCloser(remoteRepo.Store())
				if syncErr != nil {
					if errors.Is(syncErr, syncer.ErrSensitivePlaintextBlocked) {
						return &ExitError{Code: ExitSensitiveBlocked, Err: syncErr}
					}
					return syncErr
				}
				reports = append(reports, rep)
			}

			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), map[string]any{
					"direction": direction,
					"reports":   reports,
				}, app.secrets)
			}
			if !app.quiet {
				for _, rep := range reports {
					writeLine(cmd.OutOrStdout(), app.secrets, "Sync %s [%s]: manifests_synced=%d skipped=%d blobs_transferred=%d deduped=%d bytes=%d",
						rep.Direction, rep.RemoteName, len(rep.ManifestsSynced), len(rep.ManifestsSkipped), rep.BlobsTransferred, rep.BlobsDeduped, rep.BytesTransferred)
				}
			}
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&remoteName, "remote", "", "registered remote name to sync with")
	f.BoolVar(&syncAll, "all", false, "sync with all registered remotes")
	f.BoolVar(&pullIndex, "pull-index", false, "on pull, index manifests into catalog as remote-only without downloading blobs")
	f.StringSliceVar(&snapshotIDs, "snapshot", nil, "specific snapshot ID(s) to sync")
	f.BoolVar(&allowPlaintextSensitive, "allow-plaintext-sensitive", false, "override sensitive plaintext block on unencrypted remotes (human-only)")
	f.IntVar(&concurrencyFlag, "concurrency", 0, "number of concurrent upload workers (defaults to config daemon.concurrency)")
	return cmd
}

func selectSyncTargets(cfg *config.Config, remoteName string, syncAll bool) ([]config.RemoteConfig, error) {
	if strings.TrimSpace(remoteName) != "" {
		rCfg, ok := cfg.GetRemote(strings.TrimSpace(remoteName))
		if !ok {
			return nil, fmt.Errorf("remote %q is not registered in config allowlist", remoteName)
		}
		return []config.RemoteConfig{rCfg}, nil
	}
	if syncAll {
		if len(cfg.Remotes) == 0 {
			return nil, errors.New("no remotes registered in config")
		}
		return cfg.Remotes, nil
	}
	if len(cfg.Defaults.AutoSyncRemotes) > 0 {
		out := make([]config.RemoteConfig, 0, len(cfg.Defaults.AutoSyncRemotes))
		for _, rn := range cfg.Defaults.AutoSyncRemotes {
			rCfg, ok := cfg.GetRemote(rn)
			if !ok {
				return nil, fmt.Errorf("auto_sync_remotes entry %q is not registered in config allowlist", rn)
			}
			out = append(out, rCfg)
		}
		return out, nil
	}
	return nil, errors.New("specify --remote <name> or --all")
}
