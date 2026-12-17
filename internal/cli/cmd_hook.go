package cli

import (
	"fmt"

	"github.com/edynasty/bakguard/internal/agentkit"
	"github.com/spf13/cobra"
)

func newHookCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hook",
		Short: "Agent lifecycle hook handlers",
	}
	cmd.AddCommand(newHookPreToolCmd(app))
	return cmd
}

func newHookPreToolCmd(_ *appContext) *cobra.Command {
	var harness string

	cmd := &cobra.Command{
		Use:   "pre-tool",
		Short: "Evaluate a PreToolUse hook payload from stdin and emit harness-native decision JSON",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			decisionJSON, err := agentkit.EvalPreTool(harness, cmd.InOrStdin())
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), string(decisionJSON))
			return err
		},
	}
	cmd.Flags().StringVar(&harness, "harness", "antigravity", "hook harness format (antigravity, claude, or omp)")
	return cmd
}
