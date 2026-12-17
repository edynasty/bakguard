package cli

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/edynasty/bakguard/internal/agentkit"
	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/store/local"
	"github.com/spf13/cobra"
)

func newAgentCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agent",
		Short: "Install, inspect, or remove BakGuard rules, skill, and opt-in guardrail hooks for AI agents",
	}
	cmd.AddCommand(
		newAgentInstallCmd(app),
		newAgentStatusCmd(app),
		newAgentUninstallCmd(app),
	)
	return cmd
}

func newAgentInstallCmd(app *appContext) *cobra.Command {
	var (
		harness  string
		withHook bool
		dryRun   bool
	)

	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install BakGuard rules and skill (plus opt-in PreToolUse hook with --with-hook)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			actor := app.resolveActor(cmd)
			opts := agentkit.InstallOptions{
				Harness:  harness,
				WithHook: withHook,
				DryRun:   dryRun,
			}
			if withHook && !dryRun {
				opts.BackupFn = func(hookPath string) error {
					return backupFileViaBakguard(ctx, app, hookPath, actor)
				}
			}

			res, err := agentkit.Install(opts)
			if err != nil {
				return err
			}
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), res, app.secrets)
			}
			if !app.quiet {
				for _, r := range res.Results {
					writeLine(cmd.OutOrStdout(), app.secrets, "[%s] rule=%v skill=%v hook=%v (dry_run=%v)",
						r.Harness, r.RuleInstalled, r.SkillInstalled, r.HookInstalled, r.DryRun)
				}
			}
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&harness, "harness", "antigravity", "target agent harness (antigravity, claude, omp, codex, gemini, cursor, opencode, ..., detected, all)")
	f.BoolVar(&withHook, "with-hook", false, "also install opt-in PreToolUse guardrail hook (backs up existing hook config first)")
	f.BoolVar(&dryRun, "dry-run", false, "preview installation paths without modifying disk")
	return cmd
}

func newAgentStatusCmd(app *appContext) *cobra.Command {
	var harness string

	cmd := &cobra.Command{
		Use:   "status",
		Short: "Check installation status of BakGuard agent rules, skill, and hooks",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := agentkit.Status(agentkit.StatusOptions{Harness: harness})
			if err != nil {
				return err
			}
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), res, app.secrets)
			}
			if !app.quiet {
				for _, r := range res.Results {
					writeLine(cmd.OutOrStdout(), app.secrets, "%s\trule=%v\tskill=%v\thook=%v",
						r.Harness, r.RuleInstalled, r.SkillInstalled, r.HookInstalled)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&harness, "harness", "all", "target agent harness (antigravity, claude, omp, codex, gemini, cursor, opencode, ..., detected, all)")
	return cmd
}

func newAgentUninstallCmd(app *appContext) *cobra.Command {
	var (
		harness  string
		withHook bool
	)

	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Remove BakGuard rules, skill, and BakGuard hook entries while preserving sibling configs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			skipHook := cmd.Flags().Changed("with-hook") && !withHook
			actor := app.resolveActor(cmd)
			opts := agentkit.InstallOptions{
				Harness:  harness,
				WithHook: withHook,
				SkipHook: skipHook,
			}
			if !skipHook {
				opts.BackupFn = func(hookPath string) error {
					return backupFileViaBakguard(ctx, app, hookPath, actor)
				}
			}
			res, err := agentkit.Uninstall(opts)
			if err != nil {
				return err
			}
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), res, app.secrets)
			}
			if !app.quiet {
				for _, r := range res.Results {
					writeLine(cmd.OutOrStdout(), app.secrets, "[%s] uninstalled (rule=%v skill=%v hook=%v)",
						r.Harness, r.RuleInstalled, r.SkillInstalled, r.HookInstalled)
				}
			}
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&harness, "harness", "antigravity", "target agent harness (antigravity, claude, omp, codex, gemini, cursor, opencode, ..., detected, all)")
	f.BoolVar(&withHook, "with-hook", true, "remove BakGuard hook entry if present")
	return cmd
}

func backupFileViaBakguard(ctx context.Context, app *appContext, filePath, actor string) error {
	cfg, paths, err := app.loadConfigOptional()
	if err != nil {
		return err
	}
	if err := config.EnsureCredentialsDir(paths); err != nil {
		return err
	}
	hostID, err := config.LoadOrCreateHostID(paths)
	if err != nil {
		return err
	}
	vaultPath := cfg.Local.Path
	if strings.TrimSpace(vaultPath) == "" {
		vaultPath = paths.VaultDir
	}
	st, err := local.New("local", "local", expandTilde(vaultPath))
	if err != nil {
		return err
	}

	repo, err := openCASRepo(ctx, st, cfg.Local.KeyFile, cfg.Local.PassphraseEnv, app.secrets)
	if err != nil {
		if !errors.Is(err, cas.ErrRepoNotInitialized) {
			return err
		}
		repo, _, err = initCASRepo(ctx, st, false, "", "", "local", paths, app.secrets)
		if err != nil {
			return err
		}
		if _, statErr := os.Stat(paths.ConfigFile); errors.Is(statErr, os.ErrNotExist) {
			_ = config.Save(paths.ConfigFile, cfg)
		}
	}

	cat, err := catalog.Open(paths.CatalogDB)
	if err != nil {
		return err
	}
	defer func() { _ = cat.Close() }()

	eng := &snapshot.Engine{
		Repo:        repo,
		Catalog:     cat,
		HostID:      hostID,
		MaxFileSize: cfg.Defaults.MaxFileSize,
	}
	_, err = eng.Save(ctx, snapshot.SaveOptions{
		Path:           filePath,
		Reason:         "pre-hook-install backup before modifying " + filePath,
		RetentionClass: cas.RetentionMilestone,
		Tags:           []string{"agent-hook-backup"},
		Actor:          actor,
	})
	return err
}
