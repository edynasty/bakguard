package onedrive

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"
)

func TestLoginPKCEAndEnvCredentials(t *testing.T) {
	t.Setenv("BAKGUARD_ONEDRIVE_CLIENT_ID", "env-od-client")
	if !HasBuiltinCredentials() {
		t.Fatal("expected HasBuiltinCredentials to be true with env var")
	}

	var gotChallenge string
	var gotVerifier string
	var gotCode string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if err := r.ParseForm(); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			gotVerifier = r.Form.Get("code_verifier")
			gotCode = r.Form.Get("code")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "od-pkce-access",
				"refresh_token": "od-pkce-refresh",
				"token_type":    "Bearer",
				"scope":         ScopePersonal,
				"expires_in":    3600,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	tokenPath := filepath.Join(t.TempDir(), "onedrive.oauth.json")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tok, err := LoginPKCE(ctx, OAuthConfig{
		ClientID:   "test-client-id",
		AuthURL:    ts.URL + "/authorize",
		TokenURL:   ts.URL + "/token",
		TokenFile:  tokenPath,
		HTTPClient: ts.Client(),
	}, func(authURL string) {
		go func() {
			u, err := url.Parse(authURL)
			if err != nil {
				return
			}
			q := u.Query()
			gotChallenge = q.Get("code_challenge")
			cb := q.Get("redirect_uri") + "?code=auth-code-123&state=" + url.QueryEscape(q.Get("state"))
			resp, err := http.Get(cb)
			if err == nil {
				_ = resp.Body.Close()
			}
		}()
	})
	if err != nil {
		t.Fatalf("LoginPKCE failed: %v", err)
	}
	if tok.AccessToken != "od-pkce-access" || tok.RefreshToken != "od-pkce-refresh" {
		t.Fatalf("unexpected token: %+v", tok)
	}
	if gotCode != "auth-code-123" {
		t.Fatalf("code = %q, want auth-code-123", gotCode)
	}
	sum := sha256.Sum256([]byte(gotVerifier))
	wantChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if gotChallenge != wantChallenge {
		t.Fatalf("PKCE challenge mismatch: got %q, want %q", gotChallenge, wantChallenge)
	}
	loaded, err := LoadToken(tokenPath)
	if err != nil || loaded.AccessToken != "od-pkce-access" {
		t.Fatalf("persisted token mismatch: %+v, err=%v", loaded, err)
	}
}
