package cli

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/daemon"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/spf13/cobra"
)

type scanOutput struct {
	Dir     string               `json:"dir"`
	Matches []snapshot.ScanMatch `json:"matches"`
	Count   int                  `json:"count"`
}

func newScanCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "scan [dir]",
		Short: "Scan a directory for legacy ad-hoc backup files (*.bak*, *.orig, *.old, *-before-YYYYMMDD*)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) > 0 {
				dir = args[0]
			}
			absDir, err := filepath.Abs(dir)
			if err != nil {
				return err
			}

			eng := &snapshot.Engine{}
			matches, err := eng.Scan(cmd.Context(), absDir)
			if err != nil {
				return err
			}
			if matches == nil {
				matches = []snapshot.ScanMatch{}
			}
			out := scanOutput{
				Dir:     absDir,
				Matches: matches,
				Count:   len(matches),
			}
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), out, app.secrets)
			}
			if !app.quiet {
				if len(matches) == 0 {
					writeLine(cmd.OutOrStdout(), app.secrets, "No legacy backup files found in %s.", absDir)
					return nil
				}
				for _, m := range matches {
					writeLine(cmd.OutOrStdout(), app.secrets, "%s -> inferred=%s (%d bytes, sensitive=%v)", m.Path, m.InferredSourcePath, m.Size, m.Sensitive)
				}
			}
			return nil
		},
	}
	return cmd
}

func newAdoptCmd(app *appContext) *cobra.Command {
	var (
		reason      string
		classStr    string
		tags        []string
		pruneSource bool
		sourcePath  string
		dryRun      bool
		sessionID   string
	)

	cmd := &cobra.Command{
		Use:   "adopt <path>...",
		Short: "Ingest legacy backup file(s) into the CAS vault with optional verified source pruning",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cfg, paths, _, _, eng, cleanup, err := openLocalVaultAndCatalog(ctx, app, false)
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

			sess := strings.TrimSpace(sessionID)
			if sess == "" {
				sess = strings.TrimSpace(os.Getenv("BAKGUARD_SESSION_ID"))
			}

			res, err := eng.Adopt(ctx, snapshot.AdoptOptions{
				Paths:              args,
				SourcePathOverride: sourcePath,
				Reason:             reason,
				RetentionClass:     retClass,
				Tags:               tags,
				Actor:              app.resolveActor(cmd),
				SessionID:          sess,
				PruneSource:        pruneSource,
				DryRun:             dryRun,
			})
			if err != nil {
				return err
			}
			if !dryRun && len(res.Items) > 0 {
				daemon.NotifySyncAsync(paths, "")
			}
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), res, app.secrets)
			}
			if !app.quiet {
				writeLine(cmd.OutOrStdout(), app.secrets, "Adopted %d legacy file(s) (dry_run=%v)", len(res.Items), res.DryRun)
				for _, it := range res.Items {
					writeLine(cmd.OutOrStdout(), app.secrets, "  %s -> snapshot=%s verified=%v pruned=%v", it.LegacyPath, it.SnapshotID, it.Verified, it.Pruned)
				}
			}
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&reason, "reason", "", "reason for adopting legacy backup(s)")
	f.StringVar(&classStr, "class", "", "retention class (ephemeral, working, milestone, archive)")
	f.StringSliceVar(&tags, "tag", nil, "additional tag(s)")
	f.BoolVar(&pruneSource, "prune-source", false, "delete legacy source file after read-back SHA-256 verification")
	f.StringVar(&sourcePath, "source-path", "", "override inferred original source_path (single-file adopt only)")
	f.BoolVar(&dryRun, "dry-run", false, "preview legacy files without modifying vault or disk")
	f.StringVar(&sessionID, "session", "", "agent/operator session identifier")
	return cmd
}
