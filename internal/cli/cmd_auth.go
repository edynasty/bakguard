package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/daemon"
	"github.com/edynasty/bakguard/internal/store/gdrive"
	"github.com/edynasty/bakguard/internal/store/onedrive"
	"github.com/spf13/cobra"
)

var (
	gdriveAuthFn   = gdrive.LoginPKCE
	onedriveAuthFn = onedrive.LoginDeviceCode
)

type authStatusEntry struct {
	Remote        string `json:"remote"`
	Type          string `json:"type"`
	TokenFile     string `json:"token_file"`
	Authenticated bool   `json:"authenticated"`
	Valid         bool   `json:"valid"`
	Expired       bool   `json:"expired"`
	HasRefresh    bool   `json:"has_refresh_token"`
	Scope         string `json:"scope,omitempty"`
	Expiry        string `json:"expiry,omitempty"`
	Error         string `json:"error,omitempty"`
}

func newAuthCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Authenticate and manage OAuth2 credentials for native cloud remotes",
	}
	cmd.AddCommand(
		newAuthLoginCmd(app),
		newAuthStatusCmd(app),
		newAuthLogoutCmd(app),
	)
	return cmd
}

func newAuthLoginCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "login <remote>",
		Short: "Run interactive OAuth2 login for a registered gdrive or onedrive remote (human-only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if config.IsAgentMode(app.resolveActor(cmd)) {
				return errors.New("auth login is forbidden in agent mode; OAuth login requires human interaction")
			}

			cfg, paths, err := app.loadConfigAndPaths()
			if err != nil {
				return err
			}

			remoteName := strings.TrimSpace(args[0])
			rCfg, ok := cfg.GetRemote(remoteName)
			if !ok {
				return fmt.Errorf("remote %q is not registered in config allowlist", remoteName)
			}
			remoteType, err := validateOAuthRemoteType(rCfg)
			if err != nil {
				return err
			}

			if err := config.EnsureCredentialsDir(paths); err != nil {
				return err
			}
			tokenFile := resolveOAuthTokenFile(rCfg, paths)

			promptW := cmd.OutOrStdout()
			if app.jsonOut {
				promptW = cmd.ErrOrStderr()
			}

			now := time.Now()
			var entry authStatusEntry
			switch remoteType {
			case "gdrive":
				tok, err := gdriveAuthFn(cmd.Context(), gdrive.OAuthConfig{
					ClientID:     rCfg.ClientID,
					ClientSecret: rCfg.ClientSecret,
					Scope:        rCfg.Scope,
					TokenFile:    tokenFile,
				}, func(authURL string) {
					if !app.quiet {
						writeLine(promptW, app.secrets, "Open this URL in your browser to authorize remote %q:\n  %s", rCfg.Name, authURL)
					}
				})
				if err != nil {
					return err
				}
				entry = buildAuthStatusEntry(rCfg, remoteType, tokenFile, tok.AccessToken, tok.RefreshToken, tok.Scope, tok.Expiry, tok.Valid(now), nil)
			case "onedrive":
				tok, err := onedriveAuthFn(cmd.Context(), onedrive.OAuthConfig{
					ClientID:    rCfg.ClientID,
					AccountType: rCfg.AccountType,
					TenantID:    rCfg.TenantID,
					Scope:       rCfg.Scope,
					TokenFile:   tokenFile,
				}, func(userCode, verifyURI, message string) {
					if app.quiet {
						return
					}
					if strings.TrimSpace(message) != "" {
						writeLine(promptW, app.secrets, "%s", message)
						return
					}
					writeLine(promptW, app.secrets, "To sign in to remote %q, open %s and enter code: %s", rCfg.Name, verifyURI, userCode)
				})
				if err != nil {
					return err
				}
				entry = buildAuthStatusEntry(rCfg, remoteType, tokenFile, tok.AccessToken, tok.RefreshToken, tok.Scope, tok.Expiry, tok.Valid(now), nil)
			}

			daemon.NotifySyncAsync(paths, rCfg.Name)

			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), entry, app.secrets)
			}
			if !app.quiet {
				exp := "unknown"
				if entry.Expiry != "" {
					exp = entry.Expiry
				}
				writeLine(cmd.OutOrStdout(), app.secrets, "Authenticated remote %q (%s); token saved to %s (expires %s)", entry.Remote, entry.Type, entry.TokenFile, exp)
			}
			return nil
		},
	}
	return cmd
}

func newAuthStatusCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status [remote]",
		Short: "Show OAuth2 token status and expiry for configured cloud remotes (tokens redacted)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, paths, err := app.loadConfigAndPaths()
			if err != nil {
				return err
			}

			var targets []config.RemoteConfig
			if len(args) == 1 {
				name := strings.TrimSpace(args[0])
				rCfg, ok := cfg.GetRemote(name)
				if !ok {
					return fmt.Errorf("remote %q is not registered in config allowlist", name)
				}
				if _, err := validateOAuthRemoteType(rCfg); err != nil {
					return err
				}
				targets = []config.RemoteConfig{rCfg}
			} else {
				for _, r := range cfg.Remotes {
					if isOAuthRemoteType(r.Type) {
						targets = append(targets, r)
					}
				}
			}

			now := time.Now()
			entries := make([]authStatusEntry, 0, len(targets))
			for _, r := range targets {
				tokenFile := resolveOAuthTokenFile(r, paths)
				entries = append(entries, inspectRemoteAuthStatus(r, tokenFile, now))
			}

			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), map[string]any{
					"remotes": entries,
					"count":   len(entries),
				}, app.secrets)
			}
			if !app.quiet {
				if len(entries) == 0 {
					writeLine(cmd.OutOrStdout(), app.secrets, "No OAuth remotes (gdrive/onedrive) configured.")
					return nil
				}
				for _, e := range entries {
					exp := e.Expiry
					if exp == "" {
						exp = "-"
					}
					writeLine(cmd.OutOrStdout(), app.secrets, "%s\ttype=%s\tauthenticated=%v\tvalid=%v\texpired=%v\texpiry=%s\ttoken_file=%s",
						e.Remote, e.Type, e.Authenticated, e.Valid, e.Expired, exp, e.TokenFile)
				}
			}
			return nil
		},
	}
	return cmd
}

func newAuthLogoutCmd(app *appContext) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "logout <remote>",
		Short: "Delete persisted OAuth2 token file for a registered remote (human-only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if config.IsAgentMode(app.resolveActor(cmd)) {
				return errors.New("auth logout is forbidden in agent mode; credentials must be managed by a human")
			}

			cfg, paths, err := app.loadConfigAndPaths()
			if err != nil {
				return err
			}

			name := strings.TrimSpace(args[0])
			rCfg, ok := cfg.GetRemote(name)
			if !ok {
				return fmt.Errorf("remote %q is not registered in config allowlist", name)
			}
			remoteType, err := validateOAuthRemoteType(rCfg)
			if err != nil {
				return err
			}

			tokenFile := resolveOAuthTokenFile(rCfg, paths)
			removed := false
			if err := os.Remove(tokenFile); err == nil {
				removed = true
			} else if !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("remove token file %q: %w", tokenFile, err)
			}

			if app.jsonOut {
				return writeJSON(cmd.OutOrStdout(), map[string]any{
					"remote":     rCfg.Name,
					"type":       remoteType,
					"token_file": tokenFile,
					"removed":    removed,
					"logged_out": true,
				}, app.secrets)
			}
			if !app.quiet {
				if removed {
					writeLine(cmd.OutOrStdout(), app.secrets, "Logged out remote %q (removed %s)", rCfg.Name, tokenFile)
				} else {
					writeLine(cmd.OutOrStdout(), app.secrets, "Remote %q already logged out (no token file at %s)", rCfg.Name, tokenFile)
				}
			}
			return nil
		},
	}
	return cmd
}

func isOAuthRemoteType(raw string) bool {
	norm := strings.ToLower(strings.TrimSpace(raw))
	return norm == "gdrive" || norm == "onedrive"
}

func validateOAuthRemoteType(r config.RemoteConfig) (string, error) {
	norm := strings.ToLower(strings.TrimSpace(r.Type))
	if norm != "gdrive" && norm != "onedrive" {
		return "", fmt.Errorf("remote %q (type=%s) does not use OAuth authentication (supported: gdrive, onedrive)", r.Name, r.Type)
	}
	return norm, nil
}

func inspectRemoteAuthStatus(r config.RemoteConfig, tokenFile string, now time.Time) authStatusEntry {
	remoteType := strings.ToLower(strings.TrimSpace(r.Type))
	switch remoteType {
	case "gdrive":
		tok, err := gdrive.LoadToken(tokenFile)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return buildAuthStatusEntry(r, remoteType, tokenFile, "", "", "", time.Time{}, false, nil)
			}
			return buildAuthStatusEntry(r, remoteType, tokenFile, "", "", "", time.Time{}, false, err)
		}
		return buildAuthStatusEntry(r, remoteType, tokenFile, tok.AccessToken, tok.RefreshToken, tok.Scope, tok.Expiry, tok.Valid(now), nil)
	case "onedrive":
		tok, err := onedrive.LoadToken(tokenFile)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return buildAuthStatusEntry(r, remoteType, tokenFile, "", "", "", time.Time{}, false, nil)
			}
			return buildAuthStatusEntry(r, remoteType, tokenFile, "", "", "", time.Time{}, false, err)
		}
		return buildAuthStatusEntry(r, remoteType, tokenFile, tok.AccessToken, tok.RefreshToken, tok.Scope, tok.Expiry, tok.Valid(now), nil)
	default:
		return buildAuthStatusEntry(r, remoteType, tokenFile, "", "", "", time.Time{}, false, fmt.Errorf("unsupported OAuth remote type %q", r.Type))
	}
}

func buildAuthStatusEntry(
	r config.RemoteConfig,
	remoteType string,
	tokenFile string,
	accessToken string,
	refreshToken string,
	scope string,
	expiry time.Time,
	valid bool,
	loadErr error,
) authStatusEntry {
	hasAccess := strings.TrimSpace(accessToken) != ""
	hasRefresh := strings.TrimSpace(refreshToken) != ""
	authenticated := loadErr == nil && (hasAccess || hasRefresh)

	entry := authStatusEntry{
		Remote:        r.Name,
		Type:          remoteType,
		TokenFile:     tokenFile,
		Authenticated: authenticated,
		Valid:         authenticated && valid,
		Expired:       authenticated && !valid,
		HasRefresh:    hasRefresh,
		Scope:         strings.TrimSpace(scope),
	}
	if !expiry.IsZero() {
		entry.Expiry = expiry.UTC().Format(time.RFC3339)
	}
	if loadErr != nil {
		entry.Error = config.Redact(loadErr.Error(), accessToken, refreshToken, r.ClientSecret)
	}
	return entry
}
