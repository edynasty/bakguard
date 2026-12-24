package cli

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/daemon"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/syncer"
	"github.com/spf13/cobra"
)

func newDaemonCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "daemon",
		Short: "Manage the background auto-sync daemon (macOS LaunchAgent / Linux systemd)",
	}

	cmd.AddCommand(
		newDaemonRunCmd(app),
		newDaemonInstallCmd(app),
		newDaemonUninstallCmd(app),
		newDaemonStatusCmd(app),
		newDaemonTriggerCmd(app),
		newDaemonLogsCmd(app),
	)
	return cmd
}

func newDaemonRunCmd(app *appContext) *cobra.Command {
	var (
		intervalFlag time.Duration
		noPullIndex  bool
		skipInitial  bool
	)
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run the background sync daemon in the foreground (used by launchd/systemd)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, paths, err := app.loadConfigOptional()
			if err != nil {
				return err
			}
			daemon.ApplyProxyConfig(cfg.EffectiveProxy())
			intervalSecs := cfg.EffectiveDaemonIntervalSeconds()
			if cmd.Flags().Changed("interval") && intervalFlag > 0 {
				intervalSecs = int(intervalFlag.Seconds())
			}
			pullIndex := cfg.EffectiveDaemonPullIndex()
			if noPullIndex {
				pullIndex = false
			}

			logger := log.New(cmd.ErrOrStderr(), "[bakguard-daemon] ", log.LstdFlags)

			runner, err := daemon.NewRunner(daemon.RunnerOptions{
				SocketPath:      daemon.SocketPath(paths),
				LogPath:         daemon.DefaultLogPath(),
				ServicePath:     daemon.ServiceFilePath(),
				IntervalSeconds: intervalSecs,
				Concurrency:     cfg.EffectiveDaemonConcurrency(),
				PullIndex:       pullIndex,
				SyncFn: func(ctx context.Context, remote string, pullIdx bool) (string, error) {
					return runDaemonSyncPass(ctx, app, remote, pullIdx)
				},
				ReloadFn: func() (int, bool, int, error) {
					c, _, loadErr := app.loadConfigOptional()
					if loadErr != nil {
						return config.DefaultDaemonIntervalSeconds, true, config.DefaultDaemonConcurrency, loadErr
					}
					daemon.ApplyProxyConfig(c.EffectiveProxy())
					return c.EffectiveDaemonIntervalSeconds(), c.EffectiveDaemonPullIndex(), c.EffectiveDaemonConcurrency(), nil
				},
				Logger:          logger,
				SkipInitialSync: skipInitial,
			})
			if err != nil {
				return err
			}

			sigCtx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return runner.Run(sigCtx)
		},
	}
	cmd.Flags().DurationVar(&intervalFlag, "interval", 0, "override sync interval (e.g. 5m, 15m)")
	cmd.Flags().BoolVar(&noPullIndex, "no-pull-index", false, "disable pulling remote-only snapshot indexes")
	cmd.Flags().BoolVar(&skipInitial, "skip-initial-sync", false, "do not run an immediate sync 3s after startup")
	return cmd
}

func runDaemonSyncPass(ctx context.Context, app *appContext, explicitRemote string, pullIndex bool) (string, error) {
	cfg, paths, localRepo, cat, eng, cleanup, err := openLocalVaultAndCatalog(ctx, app, false)
	if err != nil {
		return "", err
	}
	defer cleanup()

	targets := resolveDaemonTargets(cfg, explicitRemote)
	if len(targets) == 0 {
		return "no remote targets configured", nil
	}

	parts := make([]string, 0, len(targets))
	var errs []string
	var aggStats *syncer.TransferStats
	passStart := time.Now().UTC()
	concurrency := cfg.EffectiveDaemonConcurrency()
	for _, rCfg := range targets {
		pushed := 0
		pulledIdx := 0

		remoteRepo, openErr := openOrInitRemoteRepo(ctx, rCfg, paths, app.secrets, true)
		if openErr != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", rCfg.Name, openErr))
			continue
		}

		pushRep, pushErr := syncer.Push(ctx, localRepo, cat, remoteRepo, rCfg, syncer.PushOptions{
			AllowPlaintextSensitive: false,
			Concurrency:             concurrency,
			OnProgress: func(ps syncer.ProgressSnapshot) {
				daemon.ReportProgress(ctx, ps)
			},
		})
		if pushErr != nil {
			errs = append(errs, fmt.Sprintf("%s push: %v", rCfg.Name, pushErr))
		} else if pushRep != nil {
			pushed = len(pushRep.ManifestsSynced)
		}
		if pushRep != nil && pushRep.Stats != nil {
			if aggStats == nil {
				cp := *pushRep.Stats
				cp.StartedAt = passStart
				aggStats = &cp
			} else {
				aggStats.SnapshotsSynced += pushRep.Stats.SnapshotsSynced
				aggStats.SnapshotsSkipped += pushRep.Stats.SnapshotsSkipped
				aggStats.BlobsTransferred += pushRep.Stats.BlobsTransferred
				aggStats.BlobsDeduped += pushRep.Stats.BlobsDeduped
				aggStats.BytesTransferred += pushRep.Stats.BytesTransferred
				if pushRep.Stats.PeakSpeedBps > aggStats.PeakSpeedBps {
					aggStats.PeakSpeedBps = pushRep.Stats.PeakSpeedBps
				}
			}
		}

		if pullIndex {
			pullRep, pullErr := syncer.Pull(ctx, localRepo, cat, remoteRepo, rCfg, syncer.PullOptions{
				IndexOnly: true,
			})
			if pullErr != nil {
				errs = append(errs, fmt.Sprintf("%s pull-index: %v", rCfg.Name, pullErr))
			} else if pullRep != nil {
				pulledIdx = len(pullRep.ManifestsSynced)
			}
		}

		closeStoreIfCloser(remoteRepo.Store())
		if pullIndex {
			parts = append(parts, fmt.Sprintf("%s: pushed %d, index +%d", rCfg.Name, pushed, pulledIdx))
		} else {
			parts = append(parts, fmt.Sprintf("%s: pushed %d", rCfg.Name, pushed))
		}
	}

	summary := strings.Join(parts, "; ")
	offRep, offErr := syncer.OffloadSyncedLocal(ctx, cfg, localRepo, cat, func(gcCtx context.Context) (int64, error) {
		res, gcErr := eng.GC(gcCtx, snapshot.GCOptions{
			GraceWindow:     -1,
			ForceSingleHost: true,
		})
		if gcErr != nil {
			return 0, gcErr
		}
		return res.ReclaimedBytes, nil
	})
	if offErr != nil {
		errs = append(errs, fmt.Sprintf("offload: %v", offErr))
	} else if offRep != nil && len(offRep.OffloadedIDs) > 0 {
		summary = fmt.Sprintf("%s, offloaded %d", summary, len(offRep.OffloadedIDs))
		if aggStats != nil {
			aggStats.OffloadedCount += len(offRep.OffloadedIDs)
		}
	}

	if aggStats != nil {
		aggStats.FinishedAt = time.Now().UTC()
		dur := aggStats.FinishedAt.Sub(aggStats.StartedAt)
		if dur < time.Millisecond {
			dur = time.Millisecond
		}
		aggStats.DurationMs = dur.Milliseconds()
		aggStats.AvgSpeedBps = float64(aggStats.BytesTransferred) / dur.Seconds()
		daemon.ReportTransferStats(ctx, *aggStats)
	}

	if len(errs) > 0 {
		return summary, errors.New(strings.Join(errs, "; "))
	}
	return summary, nil
}

func resolveDaemonTargets(cfg *config.Config, explicitRemote string) []config.RemoteConfig {
	if explicitRemote = strings.TrimSpace(explicitRemote); explicitRemote != "" {
		if rc, ok := cfg.GetRemote(explicitRemote); ok {
			return []config.RemoteConfig{rc}
		}
		return nil
	}
	seen := make(map[string]struct{})
	var targets []config.RemoteConfig
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || name == "local" {
			return
		}
		if _, dup := seen[name]; dup {
			return
		}
		rc, ok := cfg.GetRemote(name)
		if !ok {
			return
		}
		seen[name] = struct{}{}
		targets = append(targets, rc)
	}
	if primary := cfg.EffectivePrimaryTarget(); primary != "local" {
		add(primary)
	}
	for _, rn := range cfg.Defaults.AutoSyncRemotes {
		add(rn)
	}
	return targets
}

func newDaemonInstallCmd(app *appContext) *cobra.Command {
	var (
		intervalFlag time.Duration
		pullIndex    bool
	)
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install and start the background sync daemon as a login service",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, paths, err := app.loadConfigOptional()
			if err != nil {
				return err
			}
			changed := false
			if cmd.Flags().Changed("interval") && intervalFlag > 0 {
				secs := int(intervalFlag.Seconds())
				if secs < config.MinDaemonIntervalSeconds {
					secs = config.MinDaemonIntervalSeconds
				}
				cfg.Daemon.IntervalSeconds = secs
				changed = true
			}
			if cmd.Flags().Changed("pull-index") {
				v := pullIndex
				cfg.Daemon.PullIndex = &v
				changed = true
			}
			if changed {
				if err := config.Save(paths.ConfigFile, cfg); err != nil {
					return err
				}
			}

			if _, err := daemon.InstallService(cmd.Context(), daemon.InstallOptions{
				BinaryPath: daemon.ResolveDaemonBinary(),
				ConfigPath: app.configFlag,
				LogPath:    daemon.DefaultLogPath(),
			}); err != nil {
				return err
			}

			sock := daemon.SocketPath(paths)
			client := daemon.NewClient(sock)
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				probeCtx, cancel := context.WithTimeout(cmd.Context(), 350*time.Millisecond)
				live, probeErr := client.GetStatus(probeCtx)
				cancel()
				if probeErr == nil && live != nil && live.Running {
					break
				}
				time.Sleep(150 * time.Millisecond)
			}

			st := daemon.CombinedStatus(cmd.Context(), cfg, paths)
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), st, app.secrets)
			}
			printDaemonStatus(cmd, &st)
			return nil
		},
	}
	cmd.Flags().DurationVar(&intervalFlag, "interval", 0, "sync interval (e.g. 5m, 15m)")
	cmd.Flags().BoolVar(&pullIndex, "pull-index", true, "also pull cross-device remote indexes")
	return cmd
}

func newDaemonUninstallCmd(app *appContext) *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall",
		Short: "Stop and uninstall the background sync daemon login service",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, paths, err := app.loadConfigOptional()
			if err != nil {
				return err
			}
			if err := daemon.UninstallService(cmd.Context()); err != nil {
				return err
			}
			st := daemon.CombinedStatus(cmd.Context(), cfg, paths)
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), st, app.secrets)
			}
			printDaemonStatus(cmd, &st)
			return nil
		},
	}
}

func newDaemonStatusCmd(app *appContext) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show background sync daemon registration and runtime status",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, paths, err := app.loadConfigOptional()
			if err != nil {
				return err
			}
			st := daemon.CombinedStatus(cmd.Context(), cfg, paths)
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), st, app.secrets)
			}
			printDaemonStatus(cmd, &st)
			return nil
		},
	}
}

func newDaemonTriggerCmd(app *appContext) *cobra.Command {
	var (
		remote string
		wait   bool
	)
	cmd := &cobra.Command{
		Use:   "trigger",
		Short: "Trigger an immediate sync run in the background daemon",
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, paths, err := app.loadConfigOptional()
			if err != nil {
				return err
			}
			st, err := daemon.NewClient(daemon.SocketPath(paths)).TriggerSync(cmd.Context(), daemon.TriggerRequest{
				Remote: strings.TrimSpace(remote),
				Wait:   wait,
			})
			if err != nil {
				return err
			}
			st.Installed = daemon.IsServiceInstalled()
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), st, app.secrets)
			}
			printDaemonStatus(cmd, st)
			return nil
		},
	}
	cmd.Flags().StringVar(&remote, "remote", "", "sync only a specific configured remote")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait until the triggered sync completes")
	return cmd
}

func newDaemonLogsCmd(app *appContext) *cobra.Command {
	var lines int
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Print recent log entries from the background sync daemon",
		RunE: func(cmd *cobra.Command, _ []string) error {
			logPath := daemon.DefaultLogPath()
			content, err := daemon.ReadRecentLogs(logPath, lines)
			if err != nil {
				return err
			}
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), map[string]any{
					"log_path": logPath,
					"content":  content,
				}, app.secrets)
			}
			if content == "" {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "(no logs yet at %s)\n", logPath)
				return nil
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), content)
			return nil
		},
	}
	cmd.Flags().IntVarP(&lines, "lines", "n", 80, "number of trailing log lines to print")
	return cmd
}

func printDaemonStatus(cmd *cobra.Command, st *daemon.Status) {
	out := cmd.OutOrStdout()
	state := "stopped"
	if st.Running {
		if st.Syncing {
			state = fmt.Sprintf("running (pid %d, syncing: %s)", st.PID, st.ActiveTask)
		} else {
			state = fmt.Sprintf("running (pid %d)", st.PID)
		}
	}
	_, _ = fmt.Fprintf(out, "Service:   %s (installed=%v)\n", state, st.Installed)
	_, _ = fmt.Fprintf(out, "Interval:  %ds (pull_index=%v)\n", st.IntervalSeconds, st.PullIndex)
	if st.BinaryPath != "" {
		_, _ = fmt.Fprintf(out, "Binary:    %s\n", st.BinaryPath)
	}
	if st.ServicePath != "" {
		_, _ = fmt.Fprintf(out, "Unit:      %s\n", st.ServicePath)
	}
	_, _ = fmt.Fprintf(out, "Socket:    %s\n", st.SocketPath)
	_, _ = fmt.Fprintf(out, "Log:       %s\n", st.LogPath)
	if !st.LastSyncAt.IsZero() {
		_, _ = fmt.Fprintf(out, "Last sync: %s (ok=%v) %s\n", st.LastSyncAt.Local().Format(time.RFC3339), st.LastSyncOK, st.LastSyncSummary)
	}
	if st.LastError != "" {
		_, _ = fmt.Fprintf(out, "Last err:  %s\n", st.LastError)
	}
	if !st.NextSyncAt.IsZero() && st.Running {
		_, _ = fmt.Fprintf(out, "Next sync: %s\n", st.NextSyncAt.Local().Format(time.RFC3339))
	}
}
