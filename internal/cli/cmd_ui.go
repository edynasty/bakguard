package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/localui"
	"github.com/spf13/cobra"
)

func newUICmd(app *appContext) *cobra.Command {
	var (
		listenAddr string
		noOpen     bool
	)

	cmd := &cobra.Command{
		Use:   "ui",
		Short: "Launch the local loopback Web Workbench (browse snapshots, visual diff, safe restore, sync, scan & adopt)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if config.IsAgentMode(app.resolveActor(cmd)) {
				return errors.New("ui is a human-only command and is forbidden in agent mode")
			}

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			cfg, paths, localRepo, cat, eng, cleanup, err := openLocalVaultAndCatalog(ctx, app, true)
			if err != nil {
				return err
			}
			defer cleanup()

			openRemote := func(rctx context.Context, rc config.RemoteConfig, initIfMissing bool) (*cas.Repo, func(), error) {
				repo, err := openOrInitRemoteRepo(rctx, rc, paths, app.secrets, initIfMissing)
				if err != nil {
					return nil, func() {}, err
				}
				return repo, func() { closeStoreIfCloser(repo.Store()) }, nil
			}

			wd, _ := os.Getwd()
			srv, err := localui.New(localui.Options{
				ListenAddr:     listenAddr,
				Paths:          paths,
				Config:         cfg,
				LocalRepo:      localRepo,
				Catalog:        cat,
				Engine:         eng,
				OpenRemote:     openRemote,
				Redact:         app.secrets.redact,
				DefaultScanDir: wd,
			})
			if err != nil {
				return err
			}

			running, err := srv.Start()
			if err != nil {
				return err
			}

			if app.jsonOut {
				_ = writeJSON(cmd.OutOrStdout(), map[string]any{
					"listen_addr": running.BoundAddr,
					"url":         running.LaunchURL,
				}, app.secrets)
			} else if !app.quiet {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "BakGuard Workbench listening on %s\n", running.BoundAddr)
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Open in browser: %s\n", running.LaunchURL)
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Press Ctrl+C to stop.")
			}

			if !noOpen {
				if openErr := openDefaultBrowser(running.LaunchURL); openErr != nil && !app.quiet && !app.jsonOut {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Note: could not open browser automatically (%v); open the URL above manually.\n", openErr)
				}
			}

			sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
			defer stop()

			serveDone := make(chan error, 1)
			go func() {
				serveDone <- running.Wait()
			}()

			select {
			case err := <-serveDone:
				return err
			case <-sigCtx.Done():
				shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = running.Shutdown(shutdownCtx)
				return <-serveDone
			}
		},
	}

	f := cmd.Flags()
	f.StringVar(&listenAddr, "listen", "127.0.0.1:0", "loopback listen address (must be 127.0.0.1, ::1, or localhost)")
	f.BoolVar(&noOpen, "no-open", false, "do not automatically open the browser")
	return cmd
}

func openDefaultBrowser(targetURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", targetURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL)
	default:
		cmd = exec.Command("xdg-open", targetURL)
	}
	return cmd.Start()
}
