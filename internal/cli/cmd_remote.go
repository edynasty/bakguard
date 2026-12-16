package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/spf13/cobra"
)

type remoteJSON struct {
	Name               string            `json:"name"`
	Type               string            `json:"type"`
	Path               string            `json:"path,omitempty"`
	Endpoint           string            `json:"endpoint,omitempty"`
	Bucket             string            `json:"bucket,omitempty"`
	Region             string            `json:"region,omitempty"`
	Prefix             string            `json:"prefix,omitempty"`
	Host               string            `json:"host,omitempty"`
	Port               int               `json:"port,omitempty"`
	User               string            `json:"user,omitempty"`
	KeyPath            string            `json:"key_path,omitempty"`
	ServerURL          string            `json:"server_url,omitempty"`
	TokenEnv           string            `json:"token_env,omitempty"`
	TokenFile          string            `json:"token_file,omitempty"`
	Username           string            `json:"username,omitempty"`
	PasswordEnv        string            `json:"password_env,omitempty"`
	AccountType        string            `json:"account_type,omitempty"`
	TenantID           string            `json:"tenant_id,omitempty"`
	Scope              string            `json:"scope,omitempty"`
	ClientID           string            `json:"client_id,omitempty"`
	ClientSecret       string            `json:"client_secret,omitempty"`
	RcloneRemote       string            `json:"rclone_remote,omitempty"`
	Encrypt            bool              `json:"encrypt,omitempty"`
	KeyFile            string            `json:"key_file,omitempty"`
	PassphraseEnv      string            `json:"passphrase_env,omitempty"`
	TrustPrivate       bool              `json:"trust_private,omitempty"`
	ForceSingleHost    bool              `json:"force_single_host,omitempty"`
	RetentionOverrides map[string]string `json:"retention_overrides,omitempty"`
}

func toRemoteJSON(r config.RemoteConfig) remoteJSON {
	return remoteJSON{
		Name:               r.Name,
		Type:               r.Type,
		Path:               r.Path,
		Endpoint:           r.Endpoint,
		Bucket:             r.Bucket,
		Region:             r.Region,
		Prefix:             r.Prefix,
		Host:               r.Host,
		Port:               r.Port,
		User:               r.User,
		KeyPath:            r.KeyPath,
		ServerURL:          r.ServerURL,
		TokenEnv:           r.TokenEnv,
		TokenFile:          r.TokenFile,
		Username:           r.Username,
		PasswordEnv:        r.PasswordEnv,
		AccountType:        r.AccountType,
		TenantID:           r.TenantID,
		Scope:              r.Scope,
		ClientID:           r.ClientID,
		ClientSecret:       r.ClientSecret,
		RcloneRemote:       r.RcloneRemote,
		Encrypt:            r.Encrypt,
		KeyFile:            r.KeyFile,
		PassphraseEnv:      r.PassphraseEnv,
		TrustPrivate:       r.TrustPrivate,
		ForceSingleHost:    r.ForceSingleHost,
		RetentionOverrides: r.RetentionOverrides,
	}
}

func newRemoteCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remote",
		Short: "Manage pre-registered remote storage targets in the allowlist",
	}
	cmd.AddCommand(
		newRemoteAddCmd(app),
		newRemoteListCmd(app),
		newRemoteTestCmd(app),
		newRemoteRemoveCmd(app),
	)
	return cmd
}

func newRemoteAddCmd(app *appContext) *cobra.Command {
	var (
		r      config.RemoteConfig
		doInit bool
	)

	cmd := &cobra.Command{
		Use:   "add <name>",
		Short: "Register a remote target in config allowlist (human-only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if config.IsAgentMode(app.resolveActor(cmd)) {
				return errors.New("remote add is forbidden in agent mode; remotes must be registered by a human")
			}

			name := strings.TrimSpace(args[0])
			if name == "" || strings.ContainsAny(name, "/\\\x00 \t") {
				return fmt.Errorf("invalid remote name %q", args[0])
			}
			r.Name = name
			r.Type = strings.ToLower(strings.TrimSpace(r.Type))
			if r.Type == "" {
				return errors.New("--type is required")
			}

			// Register inline/env secrets immediately so any error path redacts them.
			tmpCfg := &config.Config{Remotes: []config.RemoteConfig{r}}
			app.secrets.registerConfig(tmpCfg)

			if !isKnownRemoteType(r.Type) {
				return fmt.Errorf("unsupported remote type %q", r.Type)
			}

			cfg, paths, err := app.loadConfigAndPaths()
			if err != nil {
				return err
			}

			if strings.TrimSpace(r.KeyFile) != "" || strings.TrimSpace(r.PassphraseEnv) != "" {
				r.Encrypt = true
			}
			if r.Encrypt && strings.TrimSpace(r.KeyFile) == "" && strings.TrimSpace(r.PassphraseEnv) == "" {
				r.KeyFile = defaultRemoteKeyPath(paths, r.Name)
			} else if strings.TrimSpace(r.KeyFile) != "" {
				r.KeyFile = expandTilde(r.KeyFile)
			}

			ctx := cmd.Context()
			initialized := false
			keyID := ""
			if doInit {
				st, err := BuildStore(ctx, r, paths)
				if err != nil {
					return err
				}
				defer closeStoreIfCloser(st)

				repoCfg, readErr := cas.ReadRepoConfig(ctx, st)
				switch {
				case readErr == nil:
					repo, err := openCASRepo(ctx, st, r.KeyFile, r.PassphraseEnv, app.secrets)
					if err != nil {
						return err
					}
					if r.Encrypt != repo.Encrypted() {
						return fmt.Errorf("remote %q already initialized with encrypted=%v (config requested encrypted=%v)", r.Name, repo.Encrypted(), r.Encrypt)
					}
					initialized = true
					keyID = repoCfg.Encryption.KeyID
				case errors.Is(readErr, cas.ErrRepoNotInitialized):
					repo, savedKeyFile, err := initCASRepo(ctx, st, r.Encrypt, r.KeyFile, r.PassphraseEnv, r.Name, paths, app.secrets)
					if err != nil {
						return err
					}
					if savedKeyFile != "" {
						r.KeyFile = savedKeyFile
					}
					initialized = true
					keyID = repo.KeyID()
				default:
					return readErr
				}
			}

			cfg.UpsertRemote(r)
			if err := config.Save(paths.ConfigFile, cfg); err != nil {
				return err
			}

			sanitized := cfg.SanitizedCopy()
			sanRemote, _ := sanitized.GetRemote(r.Name)
			out := map[string]any{
				"remote":      toRemoteJSON(sanRemote),
				"initialized": initialized,
			}
			if keyID != "" {
				out["key_id"] = keyID
			}
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), out, app.secrets)
			}
			if !app.quiet {
				writeLine(cmd.OutOrStdout(), app.secrets, "Registered remote %q (type=%s, encrypt=%v, initialized=%v)", r.Name, r.Type, r.Encrypt, initialized)
			}
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&r.Type, "type", "", "remote backend type (local, mount, icloud, gdrive-sync, gdrive, onedrive-sync, onedrive, sftp, webdav, s3, server, rclone)")
	f.StringVar(&r.Path, "path", "", "filesystem or remote root path")
	f.StringVar(&r.Endpoint, "endpoint", "", "S3 or WebDAV endpoint URL")
	f.StringVar(&r.Bucket, "bucket", "", "S3 bucket name")
	f.StringVar(&r.Region, "region", "", "S3 region")
	f.StringVar(&r.Prefix, "prefix", "", "key prefix within remote storage")
	f.StringVar(&r.Host, "host", "", "SFTP hostname")
	f.IntVar(&r.Port, "port", 0, "SFTP port")
	f.StringVar(&r.User, "user", "", "SFTP username")
	f.StringVar(&r.KeyPath, "key-path", "", "SSH private key path")
	f.StringVar(&r.ServerURL, "server-url", "", "bakguard server base URL")
	f.StringVar(&r.TokenEnv, "token-env", "", "environment variable holding bearer token")
	f.StringVar(&r.TokenFile, "token-file", "", "path to token file")
	f.StringVar(&r.Username, "username", "", "username or S3 access key")
	f.StringVar(&r.PasswordEnv, "password-env", "", "environment variable holding password or S3 secret key")
	f.StringVar(&r.AccountType, "account-type", "", "OneDrive account type (personal or business)")
	f.StringVar(&r.TenantID, "tenant-id", "", "OneDrive tenant ID")
	f.StringVar(&r.Scope, "scope", "", "OAuth scope (e.g. drive.file or drive.appdata)")
	f.StringVar(&r.ClientID, "client-id", "", "OAuth client ID")
	f.StringVar(&r.ClientSecret, "client-secret", "", "OAuth client secret")
	f.StringVar(&r.RcloneRemote, "rclone-remote", "", "rclone remote name")
	f.BoolVar(&r.Encrypt, "encrypt", false, "enable client-side BKG1 AES-256-GCM encryption")
	f.StringVar(&r.KeyFile, "keyfile", "", "path to 32-byte DEK keyfile")
	f.StringVar(&r.PassphraseEnv, "passphrase-env", "", "environment variable holding encryption passphrase")
	f.BoolVar(&r.TrustPrivate, "trust-private", false, "allow sensitive snapshots on TLS-authenticated private server")
	f.BoolVar(&r.ForceSingleHost, "force-single-host", false, "allow GC on desktop sync directory remote")
	f.BoolVar(&doInit, "init", false, "initialize CAS repository metadata (repo.json) on remote")
	return cmd
}

func newRemoteListCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List registered remotes with secrets redacted",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, _, err := app.loadConfigAndPaths()
			if err != nil {
				return err
			}
			sanitized := cfg.SanitizedCopy()
			list := make([]remoteJSON, 0, len(sanitized.Remotes))
			for _, r := range sanitized.Remotes {
				list = append(list, toRemoteJSON(r))
			}

			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), map[string]any{
					"remotes": list,
					"count":   len(list),
				}, app.secrets)
			}
			if !app.quiet {
				if len(list) == 0 {
					writeLine(cmd.OutOrStdout(), app.secrets, "No remotes configured.")
					return nil
				}
				for _, r := range list {
					writeLine(cmd.OutOrStdout(), app.secrets, "%s\ttype=%s\tencrypt=%v\ttrust_private=%v", r.Name, r.Type, r.Encrypt, r.TrustPrivate)
				}
			}
			return nil
		},
	}
	return cmd
}

func newRemoteTestCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "test <name>",
		Short: "Verify connectivity and CAS repository status for a registered remote",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cfg, paths, err := app.loadConfigAndPaths()
			if err != nil {
				return err
			}
			rCfg, ok := cfg.GetRemote(args[0])
			if !ok {
				return fmt.Errorf("remote %q is not registered in config allowlist", args[0])
			}

			st, err := BuildStore(ctx, rCfg, paths)
			if err != nil {
				return err
			}
			defer closeStoreIfCloser(st)

			if err := st.Ping(ctx); err != nil {
				return fmt.Errorf("remote %q ping failed: %w", rCfg.Name, err)
			}

			initialized := false
			encMode := ""
			keyID := ""
			repoCfg, readErr := cas.ReadRepoConfig(ctx, st)
			if readErr == nil {
				initialized = true
				encMode = repoCfg.Encryption.Mode
				keyID = repoCfg.Encryption.KeyID
			} else if !errors.Is(readErr, cas.ErrRepoNotInitialized) {
				return fmt.Errorf("remote %q read repo.json: %w", rCfg.Name, readErr)
			}

			out := map[string]any{
				"name":            rCfg.Name,
				"type":            rCfg.Type,
				"ok":              true,
				"initialized":     initialized,
				"encryption_mode": encMode,
				"key_id":          keyID,
			}
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), out, app.secrets)
			}
			if !app.quiet {
				writeLine(cmd.OutOrStdout(), app.secrets, "Remote %q (%s) OK (initialized=%v, encryption=%s)", rCfg.Name, rCfg.Type, initialized, encMode)
			}
			return nil
		},
	}
	return cmd
}

func newRemoteRemoveCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "remove <name>",
		Aliases: []string{"rm"},
		Short:   "Remove a registered remote from config allowlist (human-only)",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if config.IsAgentMode(app.resolveActor(cmd)) {
				return errors.New("remote remove is forbidden in agent mode; remotes must be managed by a human")
			}

			cfg, paths, err := app.loadConfigAndPaths()
			if err != nil {
				return err
			}
			name := args[0]
			if !cfg.RemoveRemote(name) {
				return fmt.Errorf("remote %q not found", name)
			}
			cfg.Defaults.AutoSyncRemotes = slices.DeleteFunc(cfg.Defaults.AutoSyncRemotes, func(s string) bool {
				return s == name
			})
			if err := config.Save(paths.ConfigFile, cfg); err != nil {
				return err
			}

			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), map[string]any{
					"removed": name,
				}, app.secrets)
			}
			if !app.quiet {
				writeLine(cmd.OutOrStdout(), app.secrets, "Removed remote %q", name)
			}
			return nil
		},
	}
	return cmd
}

func isKnownRemoteType(t string) bool {
	if HasStoreBuilder(t) {
		return true
	}
	switch t {
	case "gdrive", "onedrive", "server":
		return true
	default:
		return false
	}
}

func defaultRemoteKeyPath(paths config.Paths, remoteName string) string {
	return filepath.Join(paths.CredentialsDir, remoteName+".key")
}
