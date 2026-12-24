package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/daemon"
	"github.com/edynasty/bakguard/internal/version"
	"github.com/spf13/cobra"
)

type appContext struct {
	jsonOut    bool
	configFlag string
	quiet      bool
	verbose    bool
	actorFlag  string
	secrets    *secretRegistry
}

func newAppContext() *appContext {
	return &appContext{
		actorFlag: "human",
		secrets:   newSecretRegistry(),
	}
}

func (a *appContext) resolveActor(cmd *cobra.Command) string {
	if cmd != nil && cmd.Flags().Changed("actor") {
		if trimmed := strings.TrimSpace(a.actorFlag); trimmed != "" {
			return trimmed
		}
	}
	if envActor := strings.TrimSpace(os.Getenv("BAKGUARD_ACTOR")); envActor != "" {
		return envActor
	}
	if trimmed := strings.TrimSpace(a.actorFlag); trimmed != "" {
		return trimmed
	}
	return "human"
}

func (a *appContext) resolvePaths() (config.Paths, error) {
	return config.ResolvePaths(a.configFlag)
}

func (a *appContext) loadConfigAndPaths() (*config.Config, config.Paths, error) {
	paths, err := a.resolvePaths()
	if err != nil {
		return nil, config.Paths{}, err
	}
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, paths, fmt.Errorf("bakguard is not initialized (config %q not found); run `bakguard init` first", paths.ConfigFile)
		}
		return nil, paths, err
	}
	a.secrets.registerConfig(cfg)
	return cfg, paths, nil
}

func (a *appContext) loadConfigOptional() (*config.Config, config.Paths, error) {
	paths, err := a.resolvePaths()
	if err != nil {
		return nil, config.Paths{}, err
	}
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return config.Default(paths), paths, nil
		}
		return nil, paths, err
	}
	a.secrets.registerConfig(cfg)
	return cfg, paths, nil
}

// NewRootCmd constructs the BakGuard Cobra root command with all registered subcommands.
func NewRootCmd() *cobra.Command {
	app := newAppContext()
	return newRootCmdWithApp(app)
}

func newRootCmdWithApp(app *appContext) *cobra.Command {
	root := &cobra.Command{
		Use:           "bakguard",
		Short:         "Engineering backup discipline and deduplicated 3-2-1 vault for AI agents and humans",
		Version:       version.String(),
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRun: func(_ *cobra.Command, _ []string) {
			if cfg, _, err := app.loadConfigOptional(); err == nil && cfg != nil {
				daemon.ApplyProxyConfig(cfg.EffectiveProxy())
			}
		},
	}

	pf := root.PersistentFlags()
	pf.BoolVar(&app.jsonOut, "json", false, "emit machine-readable JSON output")
	pf.StringVar(&app.configFlag, "config", "", "path to config.yaml (overrides BAKGUARD_CONFIG)")
	pf.BoolVarP(&app.quiet, "quiet", "q", false, "suppress non-essential output")
	pf.BoolVarP(&app.verbose, "verbose", "v", false, "enable verbose diagnostic output")
	pf.StringVar(&app.actorFlag, "actor", "human", "actor identifier (e.g. human or agent:antigravity; overrides BAKGUARD_ACTOR)")

	root.AddCommand(
		newInitCmd(app),
		newCheckCmd(app),
		newSaveCmd(app),
		newFindCmd(app),
		newListCmd(app),
		newShowCmd(app),
		newDiffCmd(app),
		newRestoreCmd(app),
		newScanCmd(app),
		newAdoptCmd(app),
		newRemoteCmd(app),
		newAuthCmd(app),
		newSyncCmd(app),
		newVerifyCmd(app),
		newPruneCmd(app),
		newGCCmd(app),
		newServerCmd(app),
		newDaemonCmd(app),
		newUICmd(app),
		newAgentCmd(app),
		newHookCmd(app),
		newVersionCmd(app),
	)
	return root
}

// Execute runs the BakGuard CLI against os.Args and standard stdio, returning the process exit code.
func Execute() int {
	return ExecuteArgs(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
}

// ExecuteArgs executes the CLI with explicit arguments and stdio streams, returning the exit code.
func ExecuteArgs(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	app := newAppContext()
	root := newRootCmdWithApp(app)
	root.SetArgs(args)
	if stdin != nil {
		root.SetIn(stdin)
	}
	if stdout != nil {
		root.SetOut(stdout)
	}
	if stderr != nil {
		root.SetErr(stderr)
	}

	err := root.ExecuteContext(context.Background())
	if err == nil {
		return ExitOK
	}

	code := ExitCodeError
	printed := false
	var ee *ExitError
	if errors.As(err, &ee) {
		code = ee.Code
		printed = ee.Printed
		if ee.Err == nil {
			return code
		}
		err = ee.Err
	}

	if !printed {
		msg := app.secrets.redact(err.Error())
		if app.jsonOut {
			_ = writeJSON(stderr, map[string]any{
				"error":     msg,
				"exit_code": code,
			}, app.secrets)
		} else {
			_, _ = fmt.Fprintln(stderr, "Error:", msg)
		}
	}
	return code
}
