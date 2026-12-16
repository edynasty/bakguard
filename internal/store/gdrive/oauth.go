package gdrive

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// DefaultClientID and DefaultClientSecret may be injected at build time via -ldflags.
var (
	DefaultClientID     = ""
	DefaultClientSecret = ""
)

const (
	// ScopeDriveFile grants least-privilege access only to files created or opened by BakGuard.
	ScopeDriveFile = "https://www.googleapis.com/auth/drive.file"
	// ScopeDriveAppData grants access only to BakGuard's hidden appDataFolder in Google Drive.
	ScopeDriveAppData = "https://www.googleapis.com/auth/drive.appdata"

	// DefaultAuthURL is Google's OAuth 2.0 authorization endpoint.
	DefaultAuthURL = "https://accounts.google.com/o/oauth2/v2/auth"
	// DefaultTokenURL is Google's OAuth 2.0 token endpoint.
	DefaultTokenURL = "https://oauth2.googleapis.com/token"

	tokenExpirySkew         = 60 * time.Second
	defaultOAuthHTTPTimeout = 30 * time.Second
)

// OAuthConfig configures Google Drive OAuth 2.0 PKCE authentication and token refresh.
type OAuthConfig struct {
	ClientID     string
	ClientSecret string
	Scope        string
	TokenFile    string
	AuthURL      string
	TokenURL     string
	HTTPClient   *http.Client
}

// Token stores Google Drive OAuth 2.0 credentials persisted to disk.
type Token struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	Scope        string    `json:"scope,omitempty"`
	Expiry       time.Time `json:"expiry,omitempty"`
}

// Valid reports whether the token has a non-empty access token that is not
// expired (or within a 60-second safety skew) at now.
func (t *Token) Valid(now time.Time) bool {
	if t == nil || strings.TrimSpace(t.AccessToken) == "" {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	if !t.Expiry.IsZero() && !t.Expiry.After(now.Add(tokenExpirySkew)) {
		return false
	}
	return true
}

// ResolveScope maps short Google Drive scope aliases ("drive.file", "drive.appdata")
// to their full OAuth2 scope URLs, defaulting empty input to ScopeDriveFile.
func ResolveScope(raw string) string {
	trimmed := strings.TrimSpace(raw)
	switch strings.ToLower(trimmed) {
	case "", "drive.file":
		return ScopeDriveFile
	case "drive.appdata":
		return ScopeDriveAppData
	default:
		return trimmed
	}
}

// HasBuiltinCredentials reports whether a default Google OAuth Client ID is
// compiled into the binary or provided via BAKGUARD_GDRIVE_CLIENT_ID.
func HasBuiltinCredentials() bool {
	return strings.TrimSpace(DefaultClientID) != "" || strings.TrimSpace(os.Getenv("BAKGUARD_GDRIVE_CLIENT_ID")) != ""
}

func (c OAuthConfig) resolved() OAuthConfig {
	out := c
	rawClientID := strings.TrimSpace(c.ClientID)
	out.ClientID = rawClientID
	out.ClientSecret = strings.TrimSpace(c.ClientSecret)
	if out.ClientID == "" {
		out.ClientID = strings.TrimSpace(DefaultClientID)
		if out.ClientID == "" {
			out.ClientID = strings.TrimSpace(os.Getenv("BAKGUARD_GDRIVE_CLIENT_ID"))
		}
		if out.ClientSecret == "" {
			out.ClientSecret = strings.TrimSpace(DefaultClientSecret)
			if out.ClientSecret == "" {
				out.ClientSecret = strings.TrimSpace(os.Getenv("BAKGUARD_GDRIVE_CLIENT_SECRET"))
			}
		}
	}
	out.Scope = ResolveScope(c.Scope)
	out.TokenFile = strings.TrimSpace(c.TokenFile)
	out.AuthURL = strings.TrimSpace(c.AuthURL)
	if out.AuthURL == "" {
		out.AuthURL = DefaultAuthURL
	}
	out.TokenURL = strings.TrimSpace(c.TokenURL)
	if out.TokenURL == "" {
		out.TokenURL = DefaultTokenURL
	}
	if out.HTTPClient == nil {
		out.HTTPClient = &http.Client{Timeout: defaultOAuthHTTPTimeout}
	}
	return out
}

// SaveToken atomically persists tok as JSON to path with 0700 parent directories
// and 0600 file permissions.
func SaveToken(path string, tok *Token) error {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return errors.New("gdrive oauth: save token: empty path")
	}
	if tok == nil {
		return errors.New("gdrive oauth: save token: nil token")
	}

	dir := filepath.Dir(trimmed)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("gdrive oauth: create token dir: %w", err)
	}

	data, err := json.MarshalIndent(tok, "", "  ")
	if err != nil {
		return errors.New("gdrive oauth: marshal token failed")
	}
	data = append(data, '\n')
	defer clear(data)

	tmp, err := os.CreateTemp(dir, ".tmp-token-*")
	if err != nil {
		return fmt.Errorf("gdrive oauth: create temp token file: %w", err)
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("gdrive oauth: chmod temp token file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("gdrive oauth: write temp token file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("gdrive oauth: sync temp token file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("gdrive oauth: close temp token file: %w", err)
	}
	if err := os.Rename(tmpPath, trimmed); err != nil {
		return fmt.Errorf("gdrive oauth: rename token file: %w", err)
	}
	committed = true
	return nil
}

// LoadToken reads and parses a persisted OAuth2 Token from path.
func LoadToken(path string) (*Token, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return nil, errors.New("gdrive oauth: load token: empty path")
	}
	data, err := os.ReadFile(trimmed)
	if err != nil {
		return nil, fmt.Errorf("gdrive oauth: read token %q: %w", trimmed, err)
	}
	defer clear(data)

	var tok Token
	if err := json.Unmarshal(data, &tok); err != nil {
		return nil, fmt.Errorf("gdrive oauth: decode token %q: %s", trimmed, redactText(err.Error(), tok.AccessToken, tok.RefreshToken))
	}
	return &tok, nil
}

// LoginPKCE runs an interactive OAuth 2.0 Authorization Code flow with PKCE (S256)
// using an ephemeral localhost callback listener on 127.0.0.1:0.
func LoginPKCE(ctx context.Context, cfg OAuthConfig, notifyURL func(authURL string)) (*Token, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resolved := cfg.resolved()
	if resolved.ClientID == "" {
		return nil, errors.New("gdrive oauth: client_id is required")
	}
	authBase, err := validateHTTPURL(resolved.AuthURL, "auth_url")
	if err != nil {
		return nil, fmt.Errorf("gdrive oauth: %w", err)
	}
	if _, err := validateHTTPURL(resolved.TokenURL, "token_url"); err != nil {
		return nil, fmt.Errorf("gdrive oauth: %w", err)
	}

	verifier, err := randomURLSafeString(48) // 64 URL-safe chars (RFC 7636 requires 43..128)
	if err != nil {
		return nil, fmt.Errorf("gdrive oauth: generate code_verifier: %w", err)
	}
	challengeSum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])

	state, err := randomURLSafeString(32)
	if err != nil {
		return nil, fmt.Errorf("gdrive oauth: generate state: %w", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("gdrive oauth: listen callback: %w", err)
	}
	redirectURI := "http://" + ln.Addr().String() + "/callback"

	q := authBase.Query()
	q.Set("response_type", "code")
	q.Set("client_id", resolved.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", resolved.Scope)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	q.Set("state", state)
	authBase.RawQuery = q.Encode()

	type callbackResult struct {
		code string
		err  error
	}
	resCh := make(chan callbackResult, 1)
	var once sync.Once
	deliver := func(res callbackResult) {
		once.Do(func() {
			resCh <- res
		})
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		rq := r.URL.Query()
		if oauthErr := strings.TrimSpace(rq.Get("error")); oauthErr != "" {
			desc := strings.TrimSpace(rq.Get("error_description"))
			msg := oauthErr
			if desc != "" {
				msg = oauthErr + ": " + desc
			}
			msg = redactText(msg, resolved.ClientSecret, verifier)
			http.Error(w, "Authorization failed: "+msg, http.StatusBadRequest)
			deliver(callbackResult{err: fmt.Errorf("gdrive oauth: authorization error: %s", msg)})
			return
		}

		gotState := rq.Get("state")
		if subtle.ConstantTimeCompare([]byte(gotState), []byte(state)) != 1 {
			http.Error(w, "Invalid OAuth state", http.StatusBadRequest)
			deliver(callbackResult{err: errors.New("gdrive oauth: callback state mismatch")})
			return
		}

		code := strings.TrimSpace(rq.Get("code"))
		if code == "" {
			http.Error(w, "Missing authorization code", http.StatusBadRequest)
			deliver(callbackResult{err: errors.New("gdrive oauth: callback missing code")})
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>BakGuard · 授权成功</title><style>body{margin:0;min-height:100vh;display:grid;place-items:center;background:#131417;color:#f5f5f7;font-family:-apple-system,BlinkMacSystemFont,"SF Pro Text",sans-serif}.card{padding:32px 36px;border-radius:18px;background:#1c1d22;border:1px solid rgba(255,255,255,.1);text-align:center;max-width:420px;box-shadow:0 20px 50px rgba(0,0,0,.45)}.badge{width:48px;height:48px;margin:0 auto 14px;border-radius:14px;background:rgba(48,209,88,.16);color:#30d158;display:grid;place-items:center;font-size:24px;font-weight:600}h1{margin:0 0 8px;font-size:19px}p{margin:0;font-size:13.5px;line-height:1.55;color:#a1a1a6}</style></head><body><div class="card"><div class="badge">✓</div><h1>Google Drive 授权成功</h1><p>BakGuard 已自动完成连接，你可以关闭此标签页并返回桌面应用。</p></div></body></html>`)
		deliver(callbackResult{code: code})
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	serveDone := make(chan struct{})
	go func() {
		defer close(serveDone)
		_ = srv.Serve(ln)
	}()

	shutdownServer := func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		_ = ln.Close()
		<-serveDone
	}
	defer shutdownServer()

	if notifyURL != nil {
		notifyURL(authBase.String())
	}

	var code string
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-resCh:
		if res.err != nil {
			return nil, res.err
		}
		code = res.code
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", resolved.ClientID)
	form.Set("code_verifier", verifier)
	if resolved.ClientSecret != "" {
		form.Set("client_secret", resolved.ClientSecret)
	}

	tok, err := exchangeToken(ctx, resolved, form, time.Now, verifier, code)
	if err != nil {
		return nil, err
	}
	if tok.Scope == "" {
		tok.Scope = resolved.Scope
	}
	if resolved.TokenFile != "" {
		if err := SaveToken(resolved.TokenFile, tok); err != nil {
			return nil, err
		}
	}
	return tok, nil
}

// RefreshToken exchanges refreshToken at cfg.TokenURL for a new access token,
// preserving refreshToken if the provider omits it, and persists cfg.TokenFile if set.
func RefreshToken(ctx context.Context, cfg OAuthConfig, refreshToken string) (*Token, error) {
	return refreshTokenAt(ctx, cfg, refreshToken, time.Now)
}

func refreshTokenAt(ctx context.Context, cfg OAuthConfig, refreshToken string, nowFn func() time.Time) (*Token, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resolved := cfg.resolved()
	if resolved.ClientID == "" {
		return nil, errors.New("gdrive oauth: client_id is required for token refresh")
	}
	rt := strings.TrimSpace(refreshToken)
	if rt == "" {
		return nil, errors.New("gdrive oauth: refresh_token is required")
	}
	if _, err := validateHTTPURL(resolved.TokenURL, "token_url"); err != nil {
		return nil, fmt.Errorf("gdrive oauth: %w", err)
	}

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", rt)
	form.Set("client_id", resolved.ClientID)
	if resolved.ClientSecret != "" {
		form.Set("client_secret", resolved.ClientSecret)
	}

	tok, err := exchangeToken(ctx, resolved, form, nowFn, rt)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(tok.RefreshToken) == "" {
		tok.RefreshToken = rt
	}
	if strings.TrimSpace(tok.Scope) == "" {
		tok.Scope = resolved.Scope
	}
	if resolved.TokenFile != "" {
		if err := SaveToken(resolved.TokenFile, tok); err != nil {
			return nil, err
		}
	}
	return tok, nil
}

func exchangeToken(ctx context.Context, cfg OAuthConfig, form url.Values, nowFn func() time.Time, extraSecrets ...string) (*Token, error) {
	if nowFn == nil {
		nowFn = time.Now
	}
	secrets := make([]string, 0, len(extraSecrets)+1)
	if cfg.ClientSecret != "" {
		secrets = append(secrets, cfg.ClientSecret)
	}
	secrets = append(secrets, extraSecrets...)

	encoded := form.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.TokenURL, strings.NewReader(encoded))
	if err != nil {
		return nil, fmt.Errorf("gdrive oauth: build token request: %s", redactText(err.Error(), secrets...))
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		if redacted := redactText(err.Error(), secrets...); redacted != err.Error() {
			return nil, fmt.Errorf("gdrive oauth: token request: %s", redacted)
		}
		return nil, fmt.Errorf("gdrive oauth: token request: %w", err)
	}
	defer drainAndClose(resp.Body)

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("gdrive oauth: read token response: %s", redactText(err.Error(), secrets...))
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, formatOAuthHTTPError(resp.StatusCode, body, secrets...)
	}

	var payload struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		Scope        string `json:"scope"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("gdrive oauth: decode token response: %s", redactText(err.Error(), secrets...))
	}
	if strings.TrimSpace(payload.AccessToken) == "" {
		return nil, errors.New("gdrive oauth: token response missing access_token")
	}

	tok := &Token{
		AccessToken:  payload.AccessToken,
		RefreshToken: payload.RefreshToken,
		TokenType:    strings.TrimSpace(payload.TokenType),
		Scope:        strings.TrimSpace(payload.Scope),
	}
	if tok.TokenType == "" {
		tok.TokenType = "Bearer"
	}
	if payload.ExpiresIn > 0 {
		tok.Expiry = nowFn().UTC().Add(time.Duration(payload.ExpiresIn) * time.Second)
	}
	return tok, nil
}

func formatOAuthHTTPError(statusCode int, body []byte, secrets ...string) error {
	var errPayload struct {
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if json.Unmarshal(body, &errPayload) == nil && errPayload.Error != "" {
		msg := redactText(errPayload.Error, secrets...)
		if errPayload.ErrorDescription != "" {
			msg += ": " + redactText(errPayload.ErrorDescription, secrets...)
		}
		return fmt.Errorf("gdrive oauth: token endpoint HTTP %d: %s", statusCode, msg)
	}
	snippet := strings.TrimSpace(string(bytes.TrimSpace(body)))
	if len(snippet) > 256 {
		snippet = snippet[:256]
	}
	snippet = redactText(snippet, secrets...)
	if snippet != "" {
		return fmt.Errorf("gdrive oauth: token endpoint HTTP %d: %s", statusCode, snippet)
	}
	return fmt.Errorf("gdrive oauth: token endpoint HTTP %d", statusCode)
}

func randomURLSafeString(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func validateHTTPURL(raw, field string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", field, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%s %q must be an http(s) URL with host", field, u.Redacted())
	}
	u.User = nil
	return u, nil
}

func redactText(text string, secrets ...string) string {
	if text == "" || len(secrets) == 0 {
		return text
	}
	out := text
	for _, s := range secrets {
		if s == "" {
			continue
		}
		out = strings.ReplaceAll(out, s, "[REDACTED]")
	}
	return out
}

func drainAndClose(rc io.ReadCloser) {
	if rc == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(rc, 64<<10))
	_ = rc.Close()
}
