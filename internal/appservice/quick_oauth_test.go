package appservice

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestExtractRcloneAuthURL(t *testing.T) {
	cases := []struct {
		name string
		line string
		want string
	}{
		{
			name: "must_ignore_redirect_url_notice_127",
			line: `2026/12/17 10:33:55 NOTICE: Make sure your Redirect URL is set to "http://127.0.0.1:53682/" in your custom config.`,
			want: "",
		},
		{
			name: "must_ignore_redirect_url_notice_localhost",
			line: `2026/12/17 10:33:56 NOTICE: Make sure your Redirect URL is set to "http://localhost:53682/" in your custom config.`,
			want: "",
		},
		{
			name: "match_google_drive_auth_url",
			line: `2026/12/17 10:33:55 NOTICE: Please go to the following link: http://127.0.0.1:53682/auth?state=0a4-O-Ie89vWxep0l0_aSA`,
			want: "http://127.0.0.1:53682/auth?state=0a4-O-Ie89vWxep0l0_aSA",
		},
		{
			name: "match_browser_fallback_notice",
			line: `2026/12/17 10:33:55 NOTICE: If your browser doesn't open automatically go to the following link: http://127.0.0.1:53682/auth?state=m2cw90gYDxLPrrVgbngeNg`,
			want: "http://127.0.0.1:53682/auth?state=m2cw90gYDxLPrrVgbngeNg",
		},
		{
			name: "match_localhost_auth_url",
			line: `Please go to the following link: http://localhost:53682/auth?state=Jqd5hghSYopvoX0POg64ag`,
			want: "http://localhost:53682/auth?state=Jqd5hghSYopvoX0POg64ag",
		},
		{
			name: "ignore_unrelated_docs_url",
			line: `See https://rclone.org/drive/#making-your-own-client-id for how to create your own.`,
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractRcloneAuthURL(tc.line)
			if got != tc.want {
				t.Fatalf("extractRcloneAuthURL(%q) = %q, want %q", tc.line, got, tc.want)
			}
		})
	}
}

func TestExtractRcloneAuthorizeToken(t *testing.T) {
	sampleOut := strings.Join([]string{
		`2026/12/17 10:33:55 NOTICE: Make sure your Redirect URL is set to "http://127.0.0.1:53682/" in your custom config.`,
		`2026/12/17 10:33:55 NOTICE: Please go to the following link: http://127.0.0.1:53682/auth?state=abc`,
		`2026/12/17 10:34:02 NOTICE: Got code`,
		`Paste the following into your remote machine --->`,
		`{"access_token":"ya29.test-token","token_type":"Bearer","refresh_token":"1//refresh","expiry":"2026-12-17T11:34:02+08:00"}`,
		`<---End paste`,
	}, "\n")

	tok, err := extractRcloneAuthorizeToken(sampleOut)
	if err != nil {
		t.Fatalf("extractRcloneAuthorizeToken unexpected error: %v", err)
	}
	if !strings.Contains(tok, `"access_token":"ya29.test-token"`) {
		t.Fatalf("unexpected token: %s", tok)
	}

	// Fallback single-line JSON without markers.
	fallbackOut := "NOTICE: done\n{\"access_token\":\"abc123\",\"token_type\":\"Bearer\"}\n"
	tok2, err := extractRcloneAuthorizeToken(fallbackOut)
	if err != nil {
		t.Fatalf("fallback unexpected error: %v", err)
	}
	if !strings.Contains(tok2, `"access_token":"abc123"`) {
		t.Fatalf("unexpected fallback token: %s", tok2)
	}

	// Failure output without token must return an error.
	if _, err := extractRcloneAuthorizeToken("NOTICE: Auth Error: No code returned"); err == nil {
		t.Fatal("expected error when no token is present")
	}
}

func TestBuildRcloneProviderPlan(t *testing.T) {
	authArgs, backend, createArgs := buildRcloneProviderPlan("gdrive")
	if backend != "drive" {
		t.Fatalf("gdrive backend = %q, want drive", backend)
	}
	if len(authArgs) != 4 || authArgs[0] != "authorize" || authArgs[1] != "drive" || authArgs[3] != "--auth-no-open-browser" {
		t.Fatalf("unexpected gdrive authArgs: %v", authArgs)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(authArgs[2])
	if err != nil {
		t.Fatalf("gdrive blob not valid RawURLEncoding base64: %v", err)
	}
	var m map[string]string
	if err := json.Unmarshal(decoded, &m); err != nil || m["scope"] != "drive.file" {
		t.Fatalf("gdrive blob decoded = %s, want scope=drive.file", string(decoded))
	}
	if !strings.Contains(strings.Join(createArgs, " "), "config_shared_client_id=true") {
		t.Fatalf("expected config_shared_client_id=true in gdrive createArgs: %v", createArgs)
	}

	odArgs, odBackend, _ := buildRcloneProviderPlan("onedrive")
	if odBackend != "onedrive" || odArgs[len(odArgs)-1] != "--auth-no-open-browser" {
		t.Fatalf("unexpected onedrive plan: %q %v", odBackend, odArgs)
	}

	dbArgs, dbBackend, _ := buildRcloneProviderPlan("dropbox")
	if dbBackend != "dropbox" || dbArgs[len(dbArgs)-1] != "--auth-no-open-browser" {
		t.Fatalf("unexpected dropbox plan: %q %v", dbBackend, dbArgs)
	}
}

func TestCancelQuickAuth(t *testing.T) {
	svc := New(Options{})
	if svc.CancelQuickAuth() {
		t.Fatal("CancelQuickAuth should return false when idle")
	}

	ctx1, finish1 := svc.beginQuickAuth(context.Background(), time.Minute)
	ctx2, finish2 := svc.beginQuickAuth(context.Background(), time.Minute)
	defer finish2()

	if ctx1.Err() == nil {
		t.Fatal("starting a second quick auth must cancel the previous one")
	}
	// Finishing the already-superseded flow must NOT clear ctx2's cancel handle.
	finish1()

	if !svc.CancelQuickAuth() {
		t.Fatal("CancelQuickAuth should cancel active ctx2")
	}
	if ctx2.Err() == nil {
		t.Fatal("ctx2 should be cancelled")
	}
}
