package cli

import (
	"github.com/edynasty/bakguard/internal/version"
	"github.com/spf13/cobra"
)

func newVersionCmd(app *appContext) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print BakGuard version and build metadata",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			info := version.Current()
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), info, app.secrets)
			}
			writeLine(cmd.OutOrStdout(), app.secrets, "bakguard %s (%s/%s, %s)", info.Version, info.OS, info.Arch, info.GoVersion)
			if info.Commit != "" {
				writeLine(cmd.OutOrStdout(), app.secrets, "commit: %s", info.Commit)
			}
			if info.BuildTime != "" {
				writeLine(cmd.OutOrStdout(), app.secrets, "built:  %s", info.BuildTime)
			}
			return nil
		},
	}
}
