package onedrive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultClientID may be injected at build time via -ldflags.
var DefaultClientID = ""

const (
	// AccountPersonal targets personal Microsoft OneDrive accounts using the
	// consumers tenant and the least-privilege AppFolder scope.
	AccountPersonal = "personal"
	// AccountBusiness targets Microsoft 365 Work/School accounts using the
	// configured TenantID (or organizations) and /Apps/BakGuard under drive root.
	AccountBusiness = "business"

	// DefaultAuthorityBase is the base Microsoft Entra / Live identity endpoint.
	DefaultAuthorityBase = "https://login.microsoftonline.com"

	// ScopePersonal requests least-privilege AppFolder access plus offline refresh tokens.
	ScopePersonal = "Files.ReadWrite.AppFolder offline_access"
	// ScopeBusiness requests OneDrive read/write access plus offline refresh tokens.
	ScopeBusiness = "Files.ReadWrite offline_access"

	tokenExpirySkew            = 60 * time.Second
	defaultOAuthHTTPTimeout    = 30 * time.Second
	defaultPollInterval        = 5 * time.Second
	defaultDeviceCodeExpiresIn = 900
)

// OAuthConfig configures Microsoft OAuth 2.0 Device Code authentication and token refresh.
type OAuthConfig struct {
	ClientID      string
	AccountType   string
	TenantID      string
	Scope         string
	TokenFile     string
	DeviceCodeURL string
	TokenURL      string
	HTTPClient    *http.Client
	Sleep         func(ctx context.Context, d time.Duration) error
}

// Token stores OneDrive OAuth 2.0 credentials persisted to disk.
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

func normalizeAccountType(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", AccountPersonal:
		return AccountPersonal, nil
	case AccountBusiness:
		return AccountBusiness, nil
	default:
		return "", fmt.Errorf("onedrive oauth: unsupported account_type %q (expected %q or %q)", raw, AccountPersonal, AccountBusiness)
	}
}

func (c OAuthConfig) resolved() (OAuthConfig, error) {
	acct, err := normalizeAccountType(c.AccountType)
	if err != nil {
		return OAuthConfig{}, err
	}

	out := c
	out.AccountType = acct
	out.ClientID = strings.TrimSpace(c.ClientID)
	if out.ClientID == "" {
		out.ClientID = strings.TrimSpace(DefaultClientID)
	}
	out.TenantID = strings.TrimSpace(c.TenantID)
	out.TokenFile = strings.TrimSpace(c.TokenFile)

	tenant := "consumers"
	defaultScope := ScopePersonal
	if acct == AccountBusiness {
		defaultScope = ScopeBusiness
		if out.TenantID != "" {
			tenant = out.TenantID
		} else {
			tenant = "organizations"
		}
	}

	out.Scope = strings.TrimSpace(c.Scope)
	if out.Scope == "" {
		out.Scope = defaultScope
	}

	out.DeviceCodeURL = strings.TrimSpace(c.DeviceCodeURL)
	if out.DeviceCodeURL == "" {
		out.DeviceCodeURL = DefaultAuthorityBase + "/" + url.PathEscape(tenant) + "/oauth2/v2.0/devicecode"
	}
	out.TokenURL = strings.TrimSpace(c.TokenURL)
	if out.TokenURL == "" {
		out.TokenURL = DefaultAuthorityBase + "/" + url.PathEscape(tenant) + "/oauth2/v2.0/token"
	}

	if out.HTTPClient == nil {
		out.HTTPClient = &http.Client{Timeout: defaultOAuthHTTPTimeout}
	}
	if out.Sleep == nil {
		out.Sleep = defaultSleep
	}
	return out, nil
}

func defaultSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// SaveToken atomically persists tok as JSON to path with 0700 parent directories
// and 0600 file permissions.
func SaveToken(path string, tok *Token) error {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return errors.New("onedrive oauth: save token: empty path")
	}
	if tok == nil {
		return errors.New("onedrive oauth: save token: nil token")
	}

	dir := filepath.Dir(trimmed)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("onedrive oauth: create token dir: %w", err)
	}

	data, err := json.MarshalIndent(tok, "", "  ")
	if err != nil {
		return errors.New("onedrive oauth: marshal token failed")
	}
	data = append(data, '\n')
	defer clear(data)

	tmp, err := os.CreateTemp(dir, ".tmp-token-*")
	if err != nil {
		return fmt.Errorf("onedrive oauth: create temp token file: %w", err)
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
		return fmt.Errorf("onedrive oauth: chmod temp token file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("onedrive oauth: write temp token file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("onedrive oauth: sync temp token file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("onedrive oauth: close temp token file: %w", err)
	}
	if err := os.Rename(tmpPath, trimmed); err != nil {
		return fmt.Errorf("onedrive oauth: rename token file: %w", err)
	}
	committed = true
	return nil
}

// LoadToken reads and parses a persisted OAuth2 Token from path.
func LoadToken(path string) (*Token, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return nil, errors.New("onedrive oauth: load token: empty path")
	}
	data, err := os.ReadFile(trimmed)
	if err != nil {
		return nil, fmt.Errorf("onedrive oauth: read token %q: %w", trimmed, err)
	}
	defer clear(data)

	var tok Token
	if err := json.Unmarshal(data, &tok); err != nil {
		return nil, fmt.Errorf("onedrive oauth: decode token %q: %s", trimmed, redactText(err.Error(), tok.AccessToken, tok.RefreshToken))
	}
	return &tok, nil
}

type deviceCodeResponse struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURL         string `json:"verification_url"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int64  `json:"expires_in"`
	Interval                int64  `json:"interval"`
	Message                 string `json:"message"`
}

// LoginDeviceCode runs the OAuth 2.0 Device Authorization Grant flow (RFC 8628),
// invoking notify with the user code, verification URI, and instructions before polling.
func LoginDeviceCode(ctx context.Context, cfg OAuthConfig, notify func(userCode, verifyURI, message string)) (*Token, error) {
	return loginDeviceCodeAt(ctx, cfg, notify, time.Now)
}

func loginDeviceCodeAt(ctx context.Context, cfg OAuthConfig, notify func(userCode, verifyURI, message string), nowFn func() time.Time) (*Token, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	resolved, err := cfg.resolved()
	if err != nil {
		return nil, err
	}
	if resolved.ClientID == "" {
		return nil, errors.New("onedrive oauth: client_id is required")
	}
	if _, err := validateHTTPURL(resolved.DeviceCodeURL, "device_code_url"); err != nil {
		return nil, fmt.Errorf("onedrive oauth: %w", err)
	}
	if _, err := validateHTTPURL(resolved.TokenURL, "token_url"); err != nil {
		return nil, fmt.Errorf("onedrive oauth: %w", err)
	}

	dc, err := requestDeviceCode(ctx, resolved)
	if err != nil {
		return nil, err
	}

	verifyURI := strings.TrimSpace(dc.VerificationURI)
	if verifyURI == "" {
		verifyURI = strings.TrimSpace(dc.VerificationURL)
	}
	if verifyURI == "" {
		verifyURI = strings.TrimSpace(dc.VerificationURIComplete)
	}
	if notify != nil {
		notify(dc.UserCode, verifyURI, dc.Message)
	}

	interval := defaultPollInterval
	if dc.Interval > 0 {
		interval = time.Duration(dc.Interval) * time.Second
	}
	expiresIn := int64(defaultDeviceCodeExpiresIn)
	if dc.ExpiresIn > 0 {
		expiresIn = dc.ExpiresIn
	}
	deadline := nowFn().Add(time.Duration(expiresIn) * time.Second)

	form := url.Values{}
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:device_code")
	form.Set("client_id", resolved.ClientID)
	form.Set("device_code", dc.DeviceCode)

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if nowFn().After(deadline) {
			return nil, errors.New("onedrive oauth: device code expired before authorization completed")
		}

		tok, pollAction, pollErr := pollDeviceToken(ctx, resolved, form, nowFn, dc.DeviceCode)
		if pollErr != nil {
			return nil, pollErr
		}
		switch pollAction {
		case pollComplete:
			if strings.TrimSpace(tok.Scope) == "" {
				tok.Scope = resolved.Scope
			}
			if resolved.TokenFile != "" {
				if err := SaveToken(resolved.TokenFile, tok); err != nil {
					return nil, err
				}
			}
			return tok, nil
		case pollSlowDown:
			interval += 5 * time.Second
			fallthrough
		case pollPending:
			if err := resolved.Sleep(ctx, interval); err != nil {
				return nil, err
			}
		}
	}
}

func requestDeviceCode(ctx context.Context, cfg OAuthConfig) (deviceCodeResponse, error) {
	form := url.Values{}
	form.Set("client_id", cfg.ClientID)
	form.Set("scope", cfg.Scope)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.DeviceCodeURL, strings.NewReader(form.Encode()))
	if err != nil {
		return deviceCodeResponse{}, fmt.Errorf("onedrive oauth: build device code request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return deviceCodeResponse{}, fmt.Errorf("onedrive oauth: device code request: %w", err)
	}
	defer drainAndClose(resp.Body)

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return deviceCodeResponse{}, fmt.Errorf("onedrive oauth: read device code response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return deviceCodeResponse{}, formatOAuthHTTPError("device code endpoint", resp.StatusCode, body)
	}

	var out deviceCodeResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return deviceCodeResponse{}, fmt.Errorf("onedrive oauth: decode device code response: %s", redactText(err.Error(), out.DeviceCode))
	}
	if strings.TrimSpace(out.DeviceCode) == "" {
		return deviceCodeResponse{}, errors.New("onedrive oauth: device code response missing device_code")
	}
	if strings.TrimSpace(out.UserCode) == "" {
		return deviceCodeResponse{}, errors.New("onedrive oauth: device code response missing user_code")
	}
	return out, nil
}

type pollState int

const (
	pollComplete pollState = iota
	pollPending
	pollSlowDown
)

func pollDeviceToken(ctx context.Context, cfg OAuthConfig, form url.Values, nowFn func() time.Time, deviceCode string) (*Token, pollState, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, 0, fmt.Errorf("onedrive oauth: build token request: %s", redactText(err.Error(), deviceCode))
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		if redacted := redactText(err.Error(), deviceCode); redacted != err.Error() {
			return nil, 0, fmt.Errorf("onedrive oauth: token request: %s", redacted)
		}
		return nil, 0, fmt.Errorf("onedrive oauth: token request: %w", err)
	}
	defer drainAndClose(resp.Body)

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, 0, fmt.Errorf("onedrive oauth: read token response: %s", redactText(err.Error(), deviceCode))
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		tok, err := decodeTokenBody(body, nowFn, deviceCode)
		if err != nil {
			return nil, 0, err
		}
		return tok, pollComplete, nil
	}

	var errPayload struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &errPayload) == nil {
		switch strings.TrimSpace(errPayload.Error) {
		case "authorization_pending":
			return nil, pollPending, nil
		case "slow_down":
			return nil, pollSlowDown, nil
		case "expired_token":
			return nil, 0, errors.New("onedrive oauth: device code expired (expired_token)")
		case "access_denied", "authorization_declined":
			return nil, 0, fmt.Errorf("onedrive oauth: authorization denied (%s)", errPayload.Error)
		}
	}
	return nil, 0, formatOAuthHTTPError("token endpoint", resp.StatusCode, body, deviceCode)
}

// RefreshToken exchanges refreshToken at cfg.TokenURL for a new access token,
// preserving refreshToken if the provider omits it, and persists cfg.TokenFile if set.
func RefreshToken(ctx context.Context, cfg OAuthConfig, refreshToken string) (*Token, error) {
	return refreshTokenAt(ctx, cfg, refreshToken, time.Now)
}

func refreshTokenAt(ctx context.Context, cfg OAuthConfig, refreshToken string, nowFn func() time.Time, extraSecrets ...string) (*Token, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resolved, err := cfg.resolved()
	if err != nil {
		return nil, err
	}
	if resolved.ClientID == "" {
		return nil, errors.New("onedrive oauth: client_id is required for token refresh")
	}
	rt := strings.TrimSpace(refreshToken)
	if rt == "" {
		return nil, errors.New("onedrive oauth: refresh_token is required")
	}
	if _, err := validateHTTPURL(resolved.TokenURL, "token_url"); err != nil {
		return nil, fmt.Errorf("onedrive oauth: %w", err)
	}

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", rt)
	form.Set("client_id", resolved.ClientID)
	if resolved.Scope != "" {
		form.Set("scope", resolved.Scope)
	}

	secrets := make([]string, 0, len(extraSecrets)+1)
	secrets = append(secrets, rt)
	secrets = append(secrets, extraSecrets...)

	tok, err := exchangeToken(ctx, resolved, form, nowFn, secrets...)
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
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("onedrive oauth: build token request: %s", redactText(err.Error(), extraSecrets...))
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		if redacted := redactText(err.Error(), extraSecrets...); redacted != err.Error() {
			return nil, fmt.Errorf("onedrive oauth: token request: %s", redacted)
		}
		return nil, fmt.Errorf("onedrive oauth: token request: %w", err)
	}
	defer drainAndClose(resp.Body)

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("onedrive oauth: read token response: %s", redactText(err.Error(), extraSecrets...))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, formatOAuthHTTPError("token endpoint", resp.StatusCode, body, extraSecrets...)
	}
	return decodeTokenBody(body, nowFn, extraSecrets...)
}

func decodeTokenBody(body []byte, nowFn func() time.Time, extraSecrets ...string) (*Token, error) {
	var payload struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		Scope        string `json:"scope"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		secrets := append([]string(nil), extraSecrets...)
		secrets = append(secrets, payload.AccessToken, payload.RefreshToken)
		return nil, fmt.Errorf("onedrive oauth: decode token response: %s", redactText(err.Error(), secrets...))
	}
	if strings.TrimSpace(payload.AccessToken) == "" {
		return nil, errors.New("onedrive oauth: token response missing access_token")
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

func formatOAuthHTTPError(endpoint string, statusCode int, body []byte, secrets ...string) error {
	var errPayload struct {
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if json.Unmarshal(body, &errPayload) == nil && errPayload.Error != "" {
		msg := redactText(errPayload.Error, secrets...)
		if errPayload.ErrorDescription != "" {
			msg += ": " + redactText(errPayload.ErrorDescription, secrets...)
		}
		return fmt.Errorf("onedrive oauth: %s HTTP %d: %s", endpoint, statusCode, msg)
	}
	snippet := strings.TrimSpace(string(bytes.TrimSpace(body)))
	if len(snippet) > 256 {
		snippet = snippet[:256]
	}
	snippet = redactText(snippet, secrets...)
	if snippet != "" {
		return fmt.Errorf("onedrive oauth: %s HTTP %d: %s", endpoint, statusCode, snippet)
	}
	return fmt.Errorf("onedrive oauth: %s HTTP %d", endpoint, statusCode)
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
