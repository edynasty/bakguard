package cli

import (
	"fmt"
	"os"
	"time"

	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/policy"
	"github.com/spf13/cobra"
)

func newCheckCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "check <path>",
		Short: "Evaluate whether a file or directory requires backup using the engineering decision gate",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := app.resolvePaths()
			if err != nil {
				return err
			}

			var lookup policy.UnexpiredLookup
			if info, statErr := os.Stat(paths.CatalogDB); statErr == nil && !info.IsDir() {
				cat, openErr := catalog.Open(paths.CatalogDB)
				if openErr != nil {
					return fmt.Errorf("open catalog: %w", openErr)
				}
				defer func() { _ = cat.Close() }()
				lookup = cat
			}

			res, err := policy.Check(args[0], lookup, time.Now().UTC())
			if err != nil {
				return err
			}

			if app.jsonOut {
				if err := writeJSON(cmd.OutOrStdout(), res, app.secrets); err != nil {
					return err
				}
			} else if !app.quiet {
				writeLine(cmd.OutOrStdout(), app.secrets, "%s (exit=%d): %s", res.Verdict, res.ExitCode, res.Reason)
				if res.ExistingSnapshotID != "" {
					writeLine(cmd.OutOrStdout(), app.secrets, "Existing snapshot: %s", res.ExistingSnapshotID)
				}
				if res.SuggestedCommand != "" {
					writeLine(cmd.OutOrStdout(), app.secrets, "Suggested: %s", res.SuggestedCommand)
				}
			}

			if res.ExitCode != ExitOK {
				return &ExitError{Code: res.ExitCode, Printed: true}
			}
			return nil
		},
	}
	return cmd
}
