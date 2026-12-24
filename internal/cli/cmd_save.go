package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/daemon"
	"github.com/edynasty/bakguard/internal/policy"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/syncer"
	"github.com/spf13/cobra"
)

type saveOutput struct {
	*cas.ManifestV1
	PrimaryTarget string   `json:"primary_target,omitempty"`
	KeptLocal     bool     `json:"kept_local"`
	MatchedRule   string   `json:"matched_rule,omitempty"`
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
		Short: "Capture a file, symlink, or directory snapshot into user-configured backup storage",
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

			saveOpts := snapshot.SaveOptions{
				Path:              args[0],
				Reason:            reason,
				RetentionClass:    retClass,
				Tags:              tags,
				Actor:             actor,
				SessionID:         sess,
				Origin:            origin,
				Excludes:          excludes,
				NoDefaultExcludes: noDefaultExcludes,
			}

			// Evaluate user-defined routing rules & primary target transparently for the Agent.
			absPath, _ := filepath.Abs(args[0])
			var routeIn config.RouteInput
			routeIn.Path = absPath
			routeIn.RetentionClass = string(retClass)
			if chk, chkErr := policy.Check(absPath, nil, time.Now()); chkErr == nil && chk != nil {
				routeIn.Sensitive = chk.Sensitive
			}
			decision := cfg.ResolveRoute(routeIn)

			var manifest *cas.ManifestV1
			var out saveOutput
			out.PrimaryTarget = decision.PrimaryTarget
			out.KeptLocal = decision.KeepLocalCopy
			out.MatchedRule = decision.RuleName

			// Direct-to-remote mode (不落本机): write CAS blobs straight to the target repository
			// without writing any blob data to local disk; index metadata in local catalog only.
			if len(syncRemotes) == 0 && decision.PrimaryTarget != "local" && !decision.KeepLocalCopy {
				rCfg, ok := cfg.GetRemote(decision.PrimaryTarget)
				if !ok {
					return fmt.Errorf("routed primary target %q is not registered in config allowlist", decision.PrimaryTarget)
				}
				if routeIn.Sensitive && !rCfg.Encrypt && !rCfg.TrustPrivate {
					return &ExitError{Code: ExitSensitiveBlocked, Err: syncer.ErrSensitivePlaintextBlocked}
				}
				remoteRepo, openErr := openOrInitRemoteRepo(ctx, rCfg, paths, app.secrets, true)
				var directErr error
				if openErr != nil {
					directErr = fmt.Errorf("open routed target %q: %w", decision.PrimaryTarget, openErr)
				} else {
					remoteEng := &snapshot.Engine{
						Repo:        remoteRepo,
						Catalog:     cat,
						HostID:      eng.HostID,
						MaxFileSize: eng.MaxFileSize,
					}
					manifest, directErr = remoteEng.Save(ctx, saveOpts)
					if directErr != nil {
						closeStoreIfCloser(remoteRepo.Store())
						if errors.Is(directErr, syncer.ErrSensitivePlaintextBlocked) {
							return &ExitError{Code: ExitSensitiveBlocked, Err: directErr}
						}
					}
				}

				if directErr != nil {
					// Remote unavailable/expired in direct-to-remote mode: spool locally so the
					// background daemon can automatically upload and offload once connectivity recovers.
					manifest, err = eng.Save(ctx, saveOpts)
					if err != nil {
						return err
					}
					out.ManifestV1 = manifest
					out.KeptLocal = true
					out.SyncWarnings = append(out.SyncWarnings, app.secrets.redact(
						fmt.Sprintf("direct target %q unavailable (%v); spooled locally for auto-sync", rCfg.Name, directErr),
					))
					daemon.NotifySyncAsync(paths, rCfg.Name)
				} else {
					if err := cat.SetHasLocalBlobs(manifest.SnapshotID, false); err != nil {
						out.SyncWarnings = append(out.SyncWarnings, app.secrets.redact(fmt.Sprintf("update local-blob flag: %v", err)))
					}
					if err := cat.MarkRemote(manifest.SnapshotID, rCfg.Name, time.Now().UTC()); err != nil {
						out.SyncWarnings = append(out.SyncWarnings, app.secrets.redact(fmt.Sprintf("mark remote %q: %v", rCfg.Name, err)))
					}
					out.ManifestV1 = manifest
					out.SyncedRemotes = append(out.SyncedRemotes, rCfg.Name)

					// Best-effort replicate to any secondary targets from the routing decision.
					for _, repName := range decision.ReplicateTo {
						repCfg, ok := cfg.GetRemote(repName)
						if !ok {
							continue
						}
						repRepo, err := openOrInitRemoteRepo(ctx, repCfg, paths, app.secrets, true)
						if err != nil {
							out.SyncWarnings = append(out.SyncWarnings, app.secrets.redact(fmt.Sprintf("replicate %q: %v", repName, err)))
							continue
						}
						_, pushErr := syncer.Push(ctx, remoteRepo, cat, repRepo, repCfg, syncer.PushOptions{
							SnapshotIDs: []string{manifest.SnapshotID},
						})
						closeStoreIfCloser(repRepo.Store())
						if pushErr != nil {
							out.SyncWarnings = append(out.SyncWarnings, app.secrets.redact(fmt.Sprintf("replicate %q: %v", repName, pushErr)))
							continue
						}
						out.SyncedRemotes = append(out.SyncedRemotes, repName)
					}
					closeStoreIfCloser(remoteRepo.Store())
					if len(out.SyncWarnings) > 0 {
						daemon.NotifySyncAsync(paths, "")
					}
				}
			} else {
				// Standard local-first save (kept on local disk + optional push to primary/replicas).
				manifest, err = eng.Save(ctx, saveOpts)
				if err != nil {
					return err
				}
				out.ManifestV1 = manifest
				out.KeptLocal = true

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
				} else {
					var pushTargets []string
					if decision.PrimaryTarget != "local" {
						pushTargets = append(pushTargets, decision.PrimaryTarget)
					}
					pushTargets = append(pushTargets, decision.ReplicateTo...)
					for _, rName := range pushTargets {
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
					if len(out.SyncWarnings) > 0 || (len(pushTargets) > 0 && len(out.SyncedRemotes) < len(pushTargets)) {
						daemon.NotifySyncAsync(paths, "")
					} else if len(pushTargets) == 0 && (cfg.EffectivePrimaryTarget() != "local" || len(cfg.Defaults.AutoSyncRemotes) > 0) {
						daemon.NotifySyncAsync(paths, "")
					}
				}
			}

			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), out, app.secrets)
			}
			if !app.quiet {
				targetDesc := out.PrimaryTarget
				if !out.KeptLocal && targetDesc != "" && targetDesc != "local" {
					targetDesc = targetDesc + " (direct, no local blobs)"
				}
				writeLine(cmd.OutOrStdout(), app.secrets, "Saved snapshot %s (%s, %d file(s), %d bytes, class=%s, target=%s, sensitive=%v)",
					manifest.SnapshotID, manifest.SourcePath, manifest.FileCount, manifest.TotalSize, manifest.RetentionClass, targetDesc, manifest.Sensitive)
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
