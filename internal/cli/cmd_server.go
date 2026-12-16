package cli

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/server"
	"github.com/edynasty/bakguard/internal/store"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

type serverStartOutput struct {
	Status         string `json:"status"`
	ListenAddr     string `json:"listen_addr"`
	TLS            bool   `json:"tls"`
	Mode           string `json:"mode"`
	Indexed        bool   `json:"indexed"`
	OffloadEnabled bool   `json:"offload_enabled"`
	OffloadTargets int    `json:"offload_targets"`
}

type tokenCreateOutput struct {
	Name        string   `json:"name"`
	Token       string   `json:"token"`
	TokenHash   string   `json:"token_hash"`
	Scopes      []string `json:"scopes"`
	HostPrefix  string   `json:"host_prefix,omitempty"`
	ShowOnce    bool     `json:"show_once"`
	YAMLSnippet string   `json:"yaml_snippet"`
}

func newServerCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Run and administer the self-hosted BakGuard AIO server",
	}
	cmd.AddCommand(
		newServerStartCmd(app),
		newServerTokenCmd(app),
		newServerExportRecoveryKitCmd(app),
	)
	return cmd
}

func newServerStartCmd(app *appContext) *cobra.Command {
	var (
		serverCfgPath string
		listenAddr    string
		dataDir       string
		tlsCert       string
		tlsKey        string
		noOffload     bool
	)

	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start the BakGuard AIO HTTP(S) server, embedded Web UI, and optional cloud offload loop",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfgPath := resolveServerConfigFlag(serverCfgPath, app.configFlag)

			var (
				cfg         *server.Config
				origDataDir string
				err         error
			)
			if cfgPath != "" {
				cfg, err = server.LoadConfig(expandTilde(cfgPath))
				if err != nil {
					return err
				}
				origDataDir = cfg.DataDir
			} else if cmd.Flags().Changed("data-dir") && strings.TrimSpace(dataDir) != "" {
				cfg = &server.Config{}
			} else {
				return errors.New("server start: --config <server.yaml> (or --data-dir) is required")
			}

			if cmd.Flags().Changed("listen") {
				cfg.ListenAddr = strings.TrimSpace(listenAddr)
			}
			if cmd.Flags().Changed("data-dir") {
				newDataDir := expandTilde(strings.TrimSpace(dataDir))
				if cfg.IndexDB == "" || (origDataDir != "" && cfg.IndexDB == filepath.Join(origDataDir, "server-index.db")) {
					cfg.IndexDB = filepath.Join(newDataDir, "server-index.db")
				}
				cfg.DataDir = newDataDir
			}
			if cmd.Flags().Changed("tls-cert") {
				cfg.TLSCertFile = expandTilde(strings.TrimSpace(tlsCert))
			}
			if cmd.Flags().Changed("tls-key") {
				cfg.TLSKeyFile = expandTilde(strings.TrimSpace(tlsKey))
			}

			if strings.TrimSpace(cfg.ListenAddr) == "" {
				cfg.ListenAddr = server.DefaultListenAddr
			}

			registerServerOffloadSecrets(app.secrets, cfg.Offload)
			if !noOffload {
				for i, o := range cfg.Offload {
					if !o.Remote.Encrypt {
						name := strings.TrimSpace(o.Name)
						if name == "" {
							name = strings.TrimSpace(o.Remote.Name)
						}
						if name == "" {
							name = fmt.Sprintf("offload-%d", i)
						}
						return fmt.Errorf("server start: offload target %q requires remote.encrypt=true (refusing plaintext cloud offload)", name)
					}
				}
			}

			paths, _ := app.resolvePaths()
			cfg.OffloadStoreBuilder = func(ctx context.Context, r config.RemoteConfig) (store.Store, error) {
				return BuildStore(ctx, r, paths)
			}
			if app.quiet {
				cfg.LogOutput = io.Discard
			} else {
				cfg.LogOutput = cmd.ErrOrStderr()
			}

			tlsEnabled := cfg.TLSCertFile != "" || cfg.TLSKeyFile != ""
			if cfg.TLSCertFile != "" || cfg.TLSKeyFile != "" {
				if cfg.TLSCertFile == "" || cfg.TLSKeyFile == "" {
					return errors.New("server: tls_cert_file and tls_key_file must both be set")
				}
				if _, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile); err != nil {
					return fmt.Errorf("server start: load TLS keypair: %w", err)
				}
			}

			srv, err := server.New(*cfg)
			if err != nil {
				return err
			}

			ln, err := net.Listen("tcp", cfg.ListenAddr)
			if err != nil {
				_ = srv.Close()
				return fmt.Errorf("server start: listen %q: %w", cfg.ListenAddr, err)
			}

			sigCtx, stopSignals := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stopSignals()

			loopCtx, loopCancel := context.WithCancel(sigCtx)
			defer loopCancel()

			offloadEnabled := !noOffload && len(cfg.Offload) > 0
			if offloadEnabled {
				srv.StartOffloadLoop(loopCtx)
			}

			httpSrv := &http.Server{
				Addr:              ln.Addr().String(),
				Handler:           srv.Handler(),
				ReadHeaderTimeout: 10 * time.Second,
			}

			serveErrCh := make(chan error, 1)
			go func() {
				if tlsEnabled {
					serveErrCh <- httpSrv.ServeTLS(ln, cfg.TLSCertFile, cfg.TLSKeyFile)
				} else {
					serveErrCh <- httpSrv.Serve(ln)
				}
			}()

			startOut := serverStartOutput{
				Status:         "listening",
				ListenAddr:     ln.Addr().String(),
				TLS:            tlsEnabled,
				Mode:           srv.Mode(),
				Indexed:        srv.Indexed(),
				OffloadEnabled: offloadEnabled,
				OffloadTargets: len(cfg.Offload),
			}
			if app.jsonOut {
				rawLine, err := json.Marshal(startOut)
				if err == nil {
					line := app.secrets.redact(string(rawLine))
					_, _ = fmt.Fprintln(cmd.OutOrStdout(), line)
				}
			} else if !app.quiet {
				scheme := "http"
				if tlsEnabled {
					scheme = "https"
				}
				writeLine(cmd.OutOrStdout(), app.secrets, "BakGuard server listening on %s://%s (mode=%s, indexed=%v, offload=%v)",
					scheme, startOut.ListenAddr, startOut.Mode, startOut.Indexed, startOut.OffloadEnabled)
			}

			select {
			case serveErr := <-serveErrCh:
				loopCancel()
				closeErr := srv.Close()
				if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
					return errors.Join(serveErr, closeErr)
				}
				return closeErr
			case <-sigCtx.Done():
				loopCancel()
				shutErr := shutdownHTTPServer(httpSrv, serveErrCh, 10*time.Second)
				closeErr := srv.Close()
				return errors.Join(shutErr, closeErr)
			}
		},
	}

	f := cmd.Flags()
	f.StringVar(&serverCfgPath, "config", "", "path to server.yaml configuration file")
	f.StringVar(&listenAddr, "listen", "", "override listen address (e.g. 127.0.0.1:8787)")
	f.StringVar(&dataDir, "data-dir", "", "override CAS storage data directory")
	f.StringVar(&tlsCert, "tls-cert", "", "override TLS certificate file path")
	f.StringVar(&tlsKey, "tls-key", "", "override TLS private key file path")
	f.BoolVar(&noOffload, "no-offload", false, "disable periodic server-to-cloud offload loop")
	return cmd
}

func newServerTokenCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "token",
		Short: "Manage Bearer tokens for bakguard server",
	}
	cmd.AddCommand(newServerTokenCreateCmd(app))
	return cmd
}

func newServerTokenCreateCmd(app *appContext) *cobra.Command {
	var (
		name       string
		scopes     []string
		hostPrefix string
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Generate a CSPRNG Bearer token, its SHA-256 hash, and a server.yaml snippet (human-only)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if config.IsAgentMode(app.resolveActor(cmd)) {
				return errors.New("server token create is forbidden in agent mode; server tokens must be created by a human")
			}

			cleanName := strings.TrimSpace(name)
			if cleanName == "" {
				return errors.New("--name is required")
			}
			normScopes, err := server.ParseScopes(scopes)
			if err != nil {
				return fmt.Errorf("invalid --scopes: %w", err)
			}
			cleanPrefix := strings.TrimSpace(hostPrefix)

			rawTok, hashHex, err := server.GenerateToken()
			if err != nil {
				return err
			}

			snippetObj := struct {
				Tokens []server.TokenRule `yaml:"tokens"`
			}{
				Tokens: []server.TokenRule{{
					Name:       cleanName,
					TokenHash:  hashHex,
					Scopes:     normScopes,
					HostPrefix: cleanPrefix,
				}},
			}
			snippetBytes, err := yaml.Marshal(snippetObj)
			if err != nil {
				return fmt.Errorf("marshal token YAML snippet: %w", err)
			}
			snippet := strings.TrimRight(string(snippetBytes), "\n")

			out := tokenCreateOutput{
				Name:        cleanName,
				Token:       rawTok,
				TokenHash:   hashHex,
				Scopes:      normScopes,
				HostPrefix:  cleanPrefix,
				ShowOnce:    true,
				YAMLSnippet: snippet,
			}

			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), out, app.secrets)
			}
			if !app.quiet {
				writeLine(cmd.OutOrStdout(), app.secrets, "Created Bearer token (shown once — store it securely; only token_hash is stored on the server):")
				writeLine(cmd.OutOrStdout(), app.secrets, "  Name:        %s", out.Name)
				writeLine(cmd.OutOrStdout(), app.secrets, "  Token:       %s", out.Token)
				writeLine(cmd.OutOrStdout(), app.secrets, "  TokenHash:   %s", out.TokenHash)
				writeLine(cmd.OutOrStdout(), app.secrets, "  Scopes:      %s", strings.Join(out.Scopes, ", "))
				if out.HostPrefix != "" {
					writeLine(cmd.OutOrStdout(), app.secrets, "  HostPrefix:  %s", out.HostPrefix)
				}
				writeLine(cmd.OutOrStdout(), app.secrets, "\nAdd to server.yaml:\n%s", out.YAMLSnippet)
			}
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&name, "name", "", "human-readable token label")
	f.StringSliceVar(&scopes, "scopes", nil, "comma-separated scopes (read,write,admin)")
	f.StringVar(&hostPrefix, "host-prefix", "", "optional host_id prefix isolation")
	return cmd
}

func newServerExportRecoveryKitCmd(app *appContext) *cobra.Command {
	var (
		serverCfgPath string
		outPath       string
	)

	cmd := &cobra.Command{
		Use:   "export-recovery-kit",
		Short: "Export a 0600 JSON disaster-recovery kit for server keys and offload targets (human-only)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if config.IsAgentMode(app.resolveActor(cmd)) {
				return errors.New("server export-recovery-kit is forbidden in agent mode; recovery keys must be managed by a human")
			}

			cfgPath := resolveServerConfigFlag(serverCfgPath, app.configFlag)
			if cfgPath == "" {
				return errors.New("server export-recovery-kit: --config <server.yaml> is required")
			}
			cleanOut := expandTilde(strings.TrimSpace(outPath))
			if cleanOut == "" {
				return errors.New("server export-recovery-kit: --out <path> is required")
			}

			cfg, err := server.LoadConfig(expandTilde(cfgPath))
			if err != nil {
				return err
			}
			registerServerOffloadSecrets(app.secrets, cfg.Offload)

			if err := server.ExportRecoveryKit(*cfg, cleanOut); err != nil {
				return err
			}

			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), map[string]any{
					"out":             cleanOut,
					"mode":            "0600",
					"offload_targets": len(cfg.Offload),
				}, app.secrets)
			}
			if !app.quiet {
				writeLine(cmd.OutOrStdout(), app.secrets, "Exported disaster-recovery kit to %s (mode 0600, offload_targets=%d)", cleanOut, len(cfg.Offload))
			}
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&serverCfgPath, "config", "", "path to server.yaml configuration file")
	f.StringVar(&outPath, "out", "", "output JSON path for recovery kit (written with 0600 permissions)")
	return cmd
}

func shutdownHTTPServer(httpSrv *http.Server, serveErrCh <-chan error, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	shutCtx, shutCancel := context.WithTimeout(context.Background(), timeout)
	shutErr := httpSrv.Shutdown(shutCtx)
	shutCancel()

	var forceCloseErr error
	if shutErr != nil {
		forceCloseErr = httpSrv.Close()
	}

	serveErr := <-serveErrCh
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	return errors.Join(shutErr, forceCloseErr, serveErr)
}

func resolveServerConfigFlag(localFlag, persistentFlag string) string {
	if s := strings.TrimSpace(localFlag); s != "" {
		return s
	}
	return strings.TrimSpace(persistentFlag)
}

func registerServerOffloadSecrets(sec *secretRegistry, offload []server.OffloadTarget) {
	if sec == nil || len(offload) == 0 {
		return
	}
	remotes := make([]config.RemoteConfig, 0, len(offload))
	for _, o := range offload {
		remotes = append(remotes, o.Remote)
	}
	sec.registerConfig(&config.Config{Remotes: remotes})
}
