package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/store/gdrive"
	"github.com/edynasty/bakguard/internal/store/onedrive"
)

func runCLIForAuthTest(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	code := ExecuteArgs(args, strings.NewReader(""), &outBuf, &errBuf)
	return code, outBuf.String(), errBuf.String()
}

func TestCLIAuthStatusAndLogout(t *testing.T) {
	tmpRoot := t.TempDir()
	home := filepath.Join(tmpRoot, "home")
	cfgFile := filepath.Join(tmpRoot, "config", "config.yaml")
	dataDir := filepath.Join(tmpRoot, "data")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("BAKGUARD_CONFIG", cfgFile)
	t.Setenv("BAKGUARD_DATA_DIR", dataDir)
	t.Setenv("BAKGUARD_AGENT_MODE", "")
	t.Setenv("BAKGUARD_ACTOR", "")

	if code, out, errOut := runCLIForAuthTest(t, "init", "--json"); code != 0 {
		t.Fatalf("init exit=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := runCLIForAuthTest(t, "remote", "add", "myod", "--type", "onedrive", "--client-id", "od-cid", "--json"); code != 0 {
		t.Fatalf("remote add onedrive exit=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := runCLIForAuthTest(t, "remote", "add", "mygd", "--type", "gdrive", "--client-id", "gd-cid", "--scope", "drive.file", "--json"); code != 0 {
		t.Fatalf("remote add gdrive exit=%d out=%s err=%s", code, out, errOut)
	}

	if !HasStoreBuilder("onedrive") || !HasStoreBuilder("gdrive") {
		t.Fatal("expected both gdrive and onedrive store builders to be registered")
	}

	// Verify BuildStore defaults token file to <CredentialsDir>/<name>.oauth.json and rejects invalid tokens cleanly.
	paths, err := config.ResolvePaths("")
	if err != nil {
		t.Fatal(err)
	}
	odDefaultTok := filepath.Join(paths.CredentialsDir, "myod.oauth.json")
	gdDefaultTok := filepath.Join(paths.CredentialsDir, "mygd.oauth.json")

	// Status before login should show authenticated=false for both remotes.
	code, out, errOut := runCLIForAuthTest(t, "auth", "status", "--json")
	if code != 0 {
		t.Fatalf("auth status exit=%d out=%s err=%s", code, out, errOut)
	}
	var statusResp struct {
		Count   int `json:"count"`
		Remotes []struct {
			Remote        string `json:"remote"`
			Type          string `json:"type"`
			TokenFile     string `json:"token_file"`
			Authenticated bool   `json:"authenticated"`
			Valid         bool   `json:"valid"`
			Expired       bool   `json:"expired"`
			Scope         string `json:"scope"`
			Expiry        string `json:"expiry"`
		} `json:"remotes"`
	}
	if err := json.Unmarshal([]byte(out), &statusResp); err != nil {
		t.Fatalf("invalid status JSON:\n%s\nerr=%v", out, err)
	}
	if statusResp.Count != 2 || len(statusResp.Remotes) != 2 {
		t.Fatalf("unexpected status count: %+v", statusResp)
	}
	for _, r := range statusResp.Remotes {
		if r.Authenticated || r.Valid || r.Expired {
			t.Fatalf("unauthenticated remote reported invalid flags: %+v", r)
		}
	}

	// Mock OAuth endpoints for OneDrive Device Code and Google Drive PKCE login.
	const (
		odAccessSecret  = "od-super-secret-access-token-xyz"
		odRefreshSecret = "od-super-secret-refresh-token-abc"
		gdAccessSecret  = "gd-super-secret-access-token-xyz"
		gdRefreshSecret = "gd-super-secret-refresh-token-abc"
	)

	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/od/devicecode":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "secret-device-code-cli",
				"user_code":        "CLI-CODE-123",
				"verification_uri": "https://microsoft.com/devicelogin",
				"expires_in":       900,
				"interval":         1,
				"message":          "Open https://microsoft.com/devicelogin and enter CLI-CODE-123",
			})
		case "/od/token":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  odAccessSecret,
				"refresh_token": odRefreshSecret,
				"token_type":    "Bearer",
				"scope":         "Files.ReadWrite.AppFolder offline_access",
				"expires_in":    3600,
			})
		case "/gd/token":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  gdAccessSecret,
				"refresh_token": gdRefreshSecret,
				"token_type":    "Bearer",
				"scope":         gdrive.ScopeDriveFile,
				"expires_in":    3600,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer oauthSrv.Close()

	origODAuth := onedriveAuthFn
	origGDAuth := gdriveAuthFn
	t.Cleanup(func() {
		onedriveAuthFn = origODAuth
		gdriveAuthFn = origGDAuth
	})
	onedriveAuthFn = func(ctx context.Context, cfg onedrive.OAuthConfig, notify func(userCode, verifyURI, message string)) (*onedrive.Token, error) {
		cfg.DeviceCodeURL = oauthSrv.URL + "/od/devicecode"
		cfg.TokenURL = oauthSrv.URL + "/od/token"
		cfg.Sleep = func(context.Context, time.Duration) error { return nil }
		return onedrive.LoginDeviceCode(ctx, cfg, notify)
	}
	gdriveAuthFn = func(ctx context.Context, cfg gdrive.OAuthConfig, notifyURL func(authURL string)) (*gdrive.Token, error) {
		cfg.AuthURL = oauthSrv.URL + "/gd/auth"
		cfg.TokenURL = oauthSrv.URL + "/gd/token"
		return gdrive.LoginPKCE(ctx, cfg, func(authURL string) {
			if notifyURL != nil {
				notifyURL(authURL)
			}
			u, _ := url.Parse(authURL)
			q := u.Query()
			resp, err := http.Get(q.Get("redirect_uri") + "?code=cli-auth-code&state=" + url.QueryEscape(q.Get("state")))
			if err == nil {
				_ = resp.Body.Close()
			}
		})
	}

	// Agent mode MUST reject auth login and auth logout.
	t.Setenv("BAKGUARD_AGENT_MODE", "1")
	if code, _, _ := runCLIForAuthTest(t, "auth", "login", "myod", "--json"); code == 0 {
		t.Fatal("auth login must fail in agent mode")
	}
	if code, _, _ := runCLIForAuthTest(t, "auth", "logout", "myod", "--json"); code == 0 {
		t.Fatal("auth logout must fail in agent mode")
	}
	t.Setenv("BAKGUARD_AGENT_MODE", "")
	if code, _, _ := runCLIForAuthTest(t, "--actor", "agent:antigravity", "auth", "login", "myod", "--json"); code == 0 {
		t.Fatal("auth login with --actor agent:antigravity must fail")
	}

	// Human login for OneDrive and Google Drive.
	code, out, errOut = runCLIForAuthTest(t, "auth", "login", "myod", "--json")
	if code != 0 {
		t.Fatalf("auth login myod exit=%d out=%s err=%s", code, out, errOut)
	}
	if !strings.Contains(errOut, "CLI-CODE-123") {
		t.Fatalf("expected device code prompt on stderr in --json mode, got stderr=%q", errOut)
	}
	for _, secret := range []string{odAccessSecret, odRefreshSecret} {
		if strings.Contains(out, secret) || strings.Contains(errOut, secret) {
			t.Fatalf("auth login myod leaked token %q: out=%s err=%s", secret, out, errOut)
		}
	}

	code, out, errOut = runCLIForAuthTest(t, "auth", "login", "mygd", "--json")
	if code != 0 {
		t.Fatalf("auth login mygd exit=%d out=%s err=%s", code, out, errOut)
	}
	if !strings.Contains(errOut, oauthSrv.URL+"/gd/auth") {
		t.Fatalf("expected auth URL prompt on stderr in --json mode, got stderr=%q", errOut)
	}
	for _, secret := range []string{gdAccessSecret, gdRefreshSecret} {
		if strings.Contains(out, secret) || strings.Contains(errOut, secret) {
			t.Fatalf("auth login mygd leaked token %q: out=%s err=%s", secret, out, errOut)
		}
	}

	// Token files must exist with 0600 permissions at default path.
	for _, tf := range []string{odDefaultTok, gdDefaultTok} {
		fi, err := os.Stat(tf)
		if err != nil {
			t.Fatalf("Stat(%q) error = %v", tf, err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("token file %q perm = %o, want 0600", tf, fi.Mode().Perm())
		}
	}

	// Overwrite OneDrive token as expired to verify status reports valid=false, expired=true, and still redacts tokens.
	if err := onedrive.SaveToken(odDefaultTok, &onedrive.Token{
		AccessToken:  odAccessSecret,
		RefreshToken: odRefreshSecret,
		TokenType:    "Bearer",
		Scope:        "Files.ReadWrite.AppFolder offline_access",
		Expiry:       time.Now().Add(-10 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	// Status should succeed even in agent mode and NEVER emit tokens.
	t.Setenv("BAKGUARD_AGENT_MODE", "1")
	code, out, errOut = runCLIForAuthTest(t, "auth", "status", "--json")
	t.Setenv("BAKGUARD_AGENT_MODE", "")
	if code != 0 {
		t.Fatalf("auth status exit=%d out=%s err=%s", code, out, errOut)
	}
	for _, secret := range []string{odAccessSecret, odRefreshSecret, gdAccessSecret, gdRefreshSecret} {
		if strings.Contains(out, secret) || strings.Contains(errOut, secret) {
			t.Fatalf("auth status leaked secret %q: %s", secret, out)
		}
	}
	if err := json.Unmarshal([]byte(out), &statusResp); err != nil {
		t.Fatalf("invalid status JSON: %v", err)
	}
	if statusResp.Count != 2 {
		t.Fatalf("status count = %d, want 2", statusResp.Count)
	}
	for _, r := range statusResp.Remotes {
		switch r.Remote {
		case "myod":
			if !r.Authenticated || r.Valid || !r.Expired || r.Expiry == "" || r.TokenFile != odDefaultTok {
				t.Fatalf("unexpected myod expired status: %+v", r)
			}
		case "mygd":
			if !r.Authenticated || !r.Valid || r.Expired || r.Expiry == "" || r.TokenFile != gdDefaultTok {
				t.Fatalf("unexpected mygd valid status: %+v", r)
			}
		default:
			t.Fatalf("unexpected remote in status: %+v", r)
		}
	}

	// Single-remote status.
	code, out, errOut = runCLIForAuthTest(t, "auth", "status", "mygd", "--json")
	if code != 0 || !strings.Contains(out, `"mygd"`) {
		t.Fatalf("auth status mygd exit=%d out=%s err=%s", code, out, errOut)
	}
	if strings.Contains(out, gdAccessSecret) || strings.Contains(out, gdRefreshSecret) {
		t.Fatalf("auth status mygd leaked token: %s", out)
	}

	// Logout deletes token file and is idempotent.
	code, out, errOut = runCLIForAuthTest(t, "auth", "logout", "myod", "--json")
	if code != 0 {
		t.Fatalf("auth logout myod exit=%d out=%s err=%s", code, out, errOut)
	}
	if _, err := os.Stat(odDefaultTok); !os.IsNotExist(err) {
		t.Fatalf("token file %q still exists after logout (err=%v)", odDefaultTok, err)
	}
	var logoutResp struct {
		Remote    string `json:"remote"`
		Removed   bool   `json:"removed"`
		LoggedOut bool   `json:"logged_out"`
	}
	if err := json.Unmarshal([]byte(out), &logoutResp); err != nil {
		t.Fatal(err)
	}
	if !logoutResp.Removed || !logoutResp.LoggedOut {
		t.Fatalf("unexpected first logout response: %+v", logoutResp)
	}

	code, out, errOut = runCLIForAuthTest(t, "auth", "logout", "myod", "--json")
	if code != 0 {
		t.Fatalf("second auth logout myod exit=%d out=%s err=%s", code, out, errOut)
	}
	if err := json.Unmarshal([]byte(out), &logoutResp); err != nil {
		t.Fatal(err)
	}
	if logoutResp.Removed || !logoutResp.LoggedOut {
		t.Fatalf("unexpected idempotent logout response: %+v", logoutResp)
	}

	// BuildStore for gdrive & onedrive returns functional stores.
	cfg, err := config.Load(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	odCfg, _ := cfg.GetRemote("myod")
	odStore, err := BuildStore(context.Background(), odCfg, paths)
	if err != nil || odStore.Type() != "onedrive" {
		t.Fatalf("BuildStore(myod) = (%v, %v)", odStore, err)
	}
	gdCfg, _ := cfg.GetRemote("mygd")
	gdStore, err := BuildStore(context.Background(), gdCfg, paths)
	if err != nil || gdStore.Type() != "gdrive" {
		t.Fatalf("BuildStore(mygd) = (%v, %v)", gdStore, err)
	}

	// Verify human-mode auth login/status/logout & remote test end-to-end against mock Graph endpoint.
	graphSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+odAccessSecret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/v1.0/me/drive/special/approot" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"approot-cli"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"itemNotFound"}}`))
	}))
	defer graphSrv.Close()

	if code, out, errOut := runCLIForAuthTest(t, "remote", "add", "myod-live", "--type", "onedrive", "--client-id", "od-cid", "--endpoint", graphSrv.URL+"/v1.0", "--json"); code != 0 {
		t.Fatalf("remote add myod-live exit=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runCLIForAuthTest(t, "auth", "login", "myod-live")
	if code != 0 || !strings.Contains(out, "CLI-CODE-123") || !strings.Contains(out, "Authenticated remote") {
		t.Fatalf("human auth login exit=%d out=%s err=%s", code, out, errOut)
	}
	if strings.Contains(out, odAccessSecret) || strings.Contains(out, odRefreshSecret) {
		t.Fatalf("human auth login leaked token: %s", out)
	}
	code, out, errOut = runCLIForAuthTest(t, "remote", "test", "myod-live", "--json")
	if code != 0 || !strings.Contains(out, `"ok": true`) {
		t.Fatalf("remote test myod-live exit=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runCLIForAuthTest(t, "auth", "status", "myod-live")
	if code != 0 || !strings.Contains(out, "myod-live") || strings.Contains(out, odAccessSecret) {
		t.Fatalf("human auth status exit=%d out=%s err=%s", code, out, errOut)
	}

	// Non-OAuth remote and unknown remote errors.
	if code, out, errOut := runCLIForAuthTest(t, "remote", "add", "loc", "--type", "local", "--path", filepath.Join(tmpRoot, "loc"), "--json"); code != 0 {
		t.Fatalf("remote add loc exit=%d out=%s err=%s", code, out, errOut)
	}
	if code, _, _ := runCLIForAuthTest(t, "auth", "status", "loc", "--json"); code == 0 {
		t.Fatal("auth status on non-OAuth remote must fail")
	}
	if code, _, _ := runCLIForAuthTest(t, "auth", "status", "does-not-exist", "--json"); code == 0 {
		t.Fatal("auth status on missing remote must fail")
	}
	if code, _, _ := runCLIForAuthTest(t, "auth", "logout", "loc", "--json"); code == 0 {
		t.Fatal("auth logout on non-OAuth remote must fail")
	}

	// Corrupt token file reports error in status without crashing.
	liveTokFile := filepath.Join(paths.CredentialsDir, "myod-live.oauth.json")
	if err := os.WriteFile(liveTokFile, []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLIForAuthTest(t, "auth", "status", "myod-live", "--json")
	if code != 0 || !strings.Contains(out, `"authenticated": false`) || !strings.Contains(out, `"error":`) {
		t.Fatalf("auth status corrupt token exit=%d out=%s err=%s", code, out, errOut)
	}
}
