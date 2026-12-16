package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/syncer"
	"github.com/spf13/cobra"
)

type saveOutput struct {
	*cas.ManifestV1
	SyncedRemotes []string `json:"synced_remotes,omitempty"`
	SyncWarnings  []string `json:"sync_warnings,omitempty"`
}

func newSaveCmd(app *appContext) *cobra.Command {
	var (
		reason            string
		classStr          string
		tags              []string
		origin            string
		sessionID         string
		noDefaultExcludes bool
		excludes          []string
		syncRemotes       []string
	)

	cmd := &cobra.Command{
		Use:   "save <path>",
		Short: "Capture a file, symlink, or directory snapshot into the local CAS vault",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cfg, paths, localRepo, cat, eng, cleanup, err := openLocalVaultAndCatalog(ctx, app, false)
			if err != nil {
				return err
			}
			defer cleanup()

			retClass := cas.RetentionClass(strings.TrimSpace(classStr))
			if retClass == "" {
				retClass = cas.RetentionClass(cfg.Defaults.RetentionClass)
			}
			if retClass == "" {
				retClass = cas.RetentionWorking
			}

			actor := app.resolveActor(cmd)
			sess := strings.TrimSpace(sessionID)
			if sess == "" {
				sess = strings.TrimSpace(os.Getenv("BAKGUARD_SESSION_ID"))
			}

			manifest, err := eng.Save(ctx, snapshot.SaveOptions{
				Path:              args[0],
				Reason:            reason,
				RetentionClass:    retClass,
				Tags:              tags,
				Actor:             actor,
				SessionID:         sess,
				Origin:            origin,
				Excludes:          excludes,
				NoDefaultExcludes: noDefaultExcludes,
			})
			if err != nil {
				return err
			}

			out := saveOutput{ManifestV1: manifest}

			// Explicit --sync <remote> fails loudly (including exit 20 on sensitive plaintext block).
			if len(syncRemotes) > 0 {
				for _, rName := range syncRemotes {
					rName = strings.TrimSpace(rName)
					if rName == "" {
						continue
					}
					rCfg, ok := cfg.GetRemote(rName)
					if !ok {
						return fmt.Errorf("remote %q is not registered in config allowlist", rName)
					}
					remoteRepo, err := openOrInitRemoteRepo(ctx, rCfg, paths, app.secrets, true)
					if err != nil {
						return err
					}
					_, pushErr := syncer.Push(ctx, localRepo, cat, remoteRepo, rCfg, syncer.PushOptions{
						SnapshotIDs: []string{manifest.SnapshotID},
					})
					closeStoreIfCloser(remoteRepo.Store())
					if pushErr != nil {
						if errors.Is(pushErr, syncer.ErrSensitivePlaintextBlocked) {
							return &ExitError{Code: ExitSensitiveBlocked, Err: pushErr}
						}
						return pushErr
					}
					out.SyncedRemotes = append(out.SyncedRemotes, rName)
				}
			} else if len(cfg.Defaults.AutoSyncRemotes) > 0 {
				// Best-effort post-save auto-sync: never fails the local save.
				for _, rName := range cfg.Defaults.AutoSyncRemotes {
					rName = strings.TrimSpace(rName)
					if rName == "" {
						continue
					}
					rCfg, ok := cfg.GetRemote(rName)
					if !ok {
						out.SyncWarnings = append(out.SyncWarnings, app.secrets.redact(fmt.Sprintf("auto-sync remote %q is not in allowlist", rName)))
						continue
					}
					remoteRepo, err := openOrInitRemoteRepo(ctx, rCfg, paths, app.secrets, true)
					if err != nil {
						out.SyncWarnings = append(out.SyncWarnings, app.secrets.redact(fmt.Sprintf("auto-sync %q: %v", rName, err)))
						continue
					}
					_, pushErr := syncer.Push(ctx, localRepo, cat, remoteRepo, rCfg, syncer.PushOptions{
						SnapshotIDs: []string{manifest.SnapshotID},
					})
					closeStoreIfCloser(remoteRepo.Store())
					if pushErr != nil {
						out.SyncWarnings = append(out.SyncWarnings, app.secrets.redact(fmt.Sprintf("auto-sync %q: %v", rName, pushErr)))
						continue
					}
					out.SyncedRemotes = append(out.SyncedRemotes, rName)
				}
			}

			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), out, app.secrets)
			}
			if !app.quiet {
				writeLine(cmd.OutOrStdout(), app.secrets, "Saved snapshot %s (%s, %d file(s), %d bytes, class=%s, sensitive=%v)",
					manifest.SnapshotID, manifest.SourcePath, manifest.FileCount, manifest.TotalSize, manifest.RetentionClass, manifest.Sensitive)
				for _, w := range out.SyncWarnings {
					writeLine(cmd.ErrOrStderr(), app.secrets, "Warning: %s", w)
				}
			}
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&reason, "reason", "", "engineering reason for taking this snapshot")
	f.StringVar(&classStr, "class", "", "retention class (ephemeral, working, milestone, archive)")
	f.StringSliceVar(&tags, "tag", nil, "snapshot tag(s)")
	f.StringVar(&origin, "origin", "", "snapshot origin (human, agent, adopted)")
	f.StringVar(&sessionID, "session", "", "agent/operator session identifier")
	f.BoolVar(&noDefaultExcludes, "no-default-excludes", false, "include default excluded directories (.git, node_modules, etc.)")
	f.StringSliceVar(&excludes, "exclude", nil, "additional file/directory base name(s) to exclude")
	f.StringSliceVar(&syncRemotes, "sync", nil, "immediately push saved snapshot to registered remote(s)")
	return cmd
}
