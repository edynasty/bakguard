package cli

import (
	"os"
	"strings"

	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/spf13/cobra"
)

func newDiffCmd(app *appContext) *cobra.Command {
	var toPath string

	cmd := &cobra.Command{
		Use:   "diff <snapshot-id>",
		Short: "Diff a snapshot against the current file or directory on disk",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			_, _, _, _, eng, cleanup, err := openLocalVaultAndCatalog(ctx, app, true)
			if err != nil {
				return err
			}
			defer cleanup()

			res, err := eng.Diff(ctx, args[0], toPath)
			if err != nil {
				return err
			}
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), res, app.secrets)
			}
			if !app.quiet {
				writeLine(cmd.OutOrStdout(), app.secrets, "Diff snapshot %s -> %s (has_changes=%v)", res.SnapshotID, res.TargetPath, res.HasChanges)
				for _, e := range res.Entries {
					if e.Status == snapshot.DiffUnchanged {
						continue
					}
					writeLine(cmd.OutOrStdout(), app.secrets, "[%s] %s: %s", e.Status, e.RelPath, e.Summary)
					if e.UnifiedDiff != "" {
						writeLine(cmd.OutOrStdout(), app.secrets, "%s", strings.TrimRight(e.UnifiedDiff, "\n"))
					}
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&toPath, "to", "", "target path on disk to compare against (defaults to snapshot source_path)")
	return cmd
}

func newRestoreCmd(app *appContext) *cobra.Command {
	var (
		toPath         string
		dryRun         bool
		mirror         bool
		noSafetyBackup bool
	)

	cmd := &cobra.Command{
		Use:   "restore <snapshot-id>",
		Short: "Atomically restore a snapshot to disk (hydrating remote blobs on demand)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			_, _, _, _, eng, cleanup, err := openLocalVaultAndCatalog(ctx, app, true)
			if err != nil {
				return err
			}
			defer cleanup()

			res, err := eng.Restore(ctx, snapshot.RestoreOptions{
				SnapshotID:     args[0],
				To:             toPath,
				DryRun:         dryRun,
				Mirror:         mirror,
				NoSafetyBackup: noSafetyBackup,
				Actor:          app.resolveActor(cmd),
				SessionID:      strings.TrimSpace(os.Getenv("BAKGUARD_SESSION_ID")),
			})
			if err != nil {
				return err
			}
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), res, app.secrets)
			}
			if !app.quiet {
				writeLine(cmd.OutOrStdout(), app.secrets, "Restored %s -> %s (dry_run=%v, files=%d, symlinks=%d, deleted=%d)",
					res.SnapshotID, res.TargetPath, res.DryRun, len(res.RestoredFiles), len(res.RestoredSymlinks), len(res.DeletedFiles))
				if res.SafetySnapshotID != "" {
					writeLine(cmd.OutOrStdout(), app.secrets, "Pre-restore safety snapshot: %s", res.SafetySnapshotID)
				}
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&toPath, "to", "", "destination path on disk (defaults to snapshot source_path)")
	f.BoolVar(&dryRun, "dry-run", false, "preview files/deletions without modifying disk")
	f.BoolVar(&mirror, "mirror", false, "delete extra files in destination directory not present in snapshot")
	f.BoolVar(&noSafetyBackup, "no-safety-backup", false, "skip automatic pre-restore safety snapshot")
	return cmd
}
