package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/store/local"
	"github.com/spf13/cobra"
)

type initOutput struct {
	ConfigFile string `json:"config_file"`
	VaultPath  string `json:"vault_path"`
	CatalogDB  string `json:"catalog_db"`
	HostID     string `json:"host_id"`
	Encrypted  bool   `json:"encrypted"`
	KeyID      string `json:"key_id,omitempty"`
	KeyFile    string `json:"key_file,omitempty"`
}

func newInitCmd(app *appContext) *cobra.Command {
	var (
		encrypt       bool
		keyFile       string
		passphraseEnv string
	)

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize BakGuard configuration, local CAS vault, host_id, and SQLite catalog",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			paths, err := app.resolvePaths()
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

			var cfg *config.Config
			if _, statErr := os.Stat(paths.ConfigFile); statErr == nil {
				cfg, err = config.Load(paths.ConfigFile)
				if err != nil {
					return err
				}
			} else if errors.Is(statErr, os.ErrNotExist) {
				cfg = config.Default(paths)
			} else {
				return fmt.Errorf("stat config %q: %w", paths.ConfigFile, statErr)
			}

			if strings.TrimSpace(keyFile) != "" || strings.TrimSpace(passphraseEnv) != "" {
				encrypt = true
			}
			if strings.TrimSpace(cfg.Local.Path) == "" {
				cfg.Local.Path = paths.VaultDir
			}

			st, err := local.New("local", "local", expandTilde(cfg.Local.Path))
			if err != nil {
				return err
			}

			repo, savedKeyFile, err := initCASRepo(ctx, st, encrypt, keyFile, passphraseEnv, "local", paths, app.secrets)
			if err != nil {
				return err
			}

			cfg.Local.Encrypt = repo.Encrypted()
			if savedKeyFile != "" {
				cfg.Local.KeyFile = savedKeyFile
				cfg.Local.PassphraseEnv = ""
			} else if strings.TrimSpace(passphraseEnv) != "" {
				cfg.Local.KeyFile = ""
				cfg.Local.PassphraseEnv = strings.TrimSpace(passphraseEnv)
			}

			cat, err := catalog.Open(paths.CatalogDB)
			if err != nil {
				return err
			}
			_ = cat.Close()

			if err := config.Save(paths.ConfigFile, cfg); err != nil {
				return err
			}

			out := initOutput{
				ConfigFile: paths.ConfigFile,
				VaultPath:  cfg.Local.Path,
				CatalogDB:  paths.CatalogDB,
				HostID:     hostID,
				Encrypted:  repo.Encrypted(),
				KeyID:      repo.KeyID(),
				KeyFile:    cfg.Local.KeyFile,
			}
			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), out, app.secrets)
			}
			if !app.quiet {
				writeLine(cmd.OutOrStdout(), app.secrets, "Initialized BakGuard vault at %s (host_id=%s, encrypted=%v)", out.VaultPath, out.HostID, out.Encrypted)
				writeLine(cmd.OutOrStdout(), app.secrets, "Config: %s", out.ConfigFile)
			}
			return nil
		},
	}

	f := cmd.Flags()
	f.BoolVar(&encrypt, "encrypt", false, "enable streaming BKG1 AES-256-GCM encryption on local vault")
	f.StringVar(&keyFile, "keyfile", "", "path to 32-byte DEK keyfile (generated if missing)")
	f.StringVar(&passphraseEnv, "passphrase-env", "", "environment variable holding encryption passphrase")
	return cmd
}
