package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/edynasty/bakguard/internal/server"
)

func TestServerEmbeddedWebUIZeroCDN(t *testing.T) {
	_, tokHash, err := server.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	srv, err := server.New(server.Config{
		DataDir: t.TempDir(),
		Tokens: []server.TokenRule{
			{Name: "reader", TokenHash: tokHash, Scopes: []string{"read"}},
		},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	defer func() { _ = srv.Close() }()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	hc := ts.Client()

	// GET / and GET /index.html return 200 HTML without requiring Bearer auth,
	// with strict CSP and zero external CDN URLs or inline scripts/styles.
	for _, uiPath := range []string{"/", "/index.html"} {
		resp, raw := doJSONReq(t, hc, http.MethodGet, ts.URL+uiPath, "", nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200 (%s)", uiPath, resp.StatusCode, raw)
		}
		ct := resp.Header.Get("Content-Type")
		if !strings.Contains(ct, "text/html") {
			t.Fatalf("GET %s Content-Type = %q, want text/html", uiPath, ct)
		}
		csp := resp.Header.Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "style-src 'self'") {
			t.Fatalf("GET %s missing strict CSP header: %q", uiPath, csp)
		}
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("GET %s missing X-Content-Type-Options: nosniff", uiPath)
		}

		html := string(raw)
		lowerHTML := strings.ToLower(html)
		if !strings.Contains(html, "/assets/app.css") || !strings.Contains(html, "/assets/app.js") {
			t.Fatalf("GET %s HTML must reference local /assets/app.css and /assets/app.js", uiPath)
		}
		if strings.Contains(lowerHTML, "http://") || strings.Contains(lowerHTML, "https://") {
			t.Fatalf("GET %s HTML contains external URL reference", uiPath)
		}
		if strings.Contains(lowerHTML, "<style") || strings.Contains(lowerHTML, "style=") || strings.Contains(lowerHTML, "onclick=") {
			t.Fatalf("GET %s HTML contains inline style or event handler violating strict CSP", uiPath)
		}
		if strings.Contains(lowerHTML, "<script>") {
			t.Fatalf("GET %s HTML contains inline <script> tag violating strict CSP", uiPath)
		}
		if !strings.Contains(html, `name="color-scheme"`) || !strings.Contains(html, `data-lang="zh-CN"`) || !strings.Contains(html, `id="theme-toggle-btn"`) {
			t.Fatalf("GET %s HTML missing color-scheme meta, i18n language switcher, or theme toggle", uiPath)
		}
	}

	// GET /favicon.ico returns embedded SVG icon without requiring Bearer auth.
	respFav, rawFav := doJSONReq(t, hc, http.MethodGet, ts.URL+"/favicon.ico", "", nil, "")
	if respFav.StatusCode != http.StatusOK || !strings.Contains(respFav.Header.Get("Content-Type"), "image/svg+xml") || !strings.Contains(string(rawFav), "<svg") {
		t.Fatalf("GET /favicon.ico = %d (%q), want 200 image/svg+xml", respFav.StatusCode, respFav.Header.Get("Content-Type"))
	}

	// GET /assets/app.css returns 200 text/css with light/dark theme support and zero CDN URLs.
	respCSS, rawCSS := doJSONReq(t, hc, http.MethodGet, ts.URL+"/assets/app.css", "", nil, "")
	if respCSS.StatusCode != http.StatusOK {
		t.Fatalf("GET /assets/app.css status = %d, want 200", respCSS.StatusCode)
	}
	if !strings.Contains(respCSS.Header.Get("Content-Type"), "text/css") {
		t.Fatalf("GET /assets/app.css Content-Type = %q", respCSS.Header.Get("Content-Type"))
	}
	cssText := strings.ToLower(string(rawCSS))
	if strings.Contains(cssText, "http://") || strings.Contains(cssText, "https://") {
		t.Fatal("app.css must not contain external http(s) URLs")
	}
	if !strings.Contains(cssText, "prefers-color-scheme") {
		t.Fatal("app.css must support light/dark theme via prefers-color-scheme")
	}

	// GET /assets/app.js returns 200 application/javascript with safe DOM rendering and sessionStorage auth.
	respJS, rawJS := doJSONReq(t, hc, http.MethodGet, ts.URL+"/assets/app.js", "", nil, "")
	if respJS.StatusCode != http.StatusOK {
		t.Fatalf("GET /assets/app.js status = %d, want 200", respJS.StatusCode)
	}
	if !strings.Contains(respJS.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("GET /assets/app.js Content-Type = %q", respJS.Header.Get("Content-Type"))
	}
	jsText := string(rawJS)
	lowerJS := strings.ToLower(jsText)
	if strings.Contains(lowerJS, "http://") || strings.Contains(lowerJS, "https://") {
		t.Fatal("app.js must not contain external http(s) URLs")
	}
	for _, banned := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "localStorage"} {
		if strings.Contains(jsText, banned) {
			t.Fatalf("app.js must not use %q", banned)
		}
	}
	for _, required := range []string{"sessionStorage", "/api/v1/health", "/api/v1/stats", "/api/v1/snapshots", "'zh-CN'", "Intl.DateTimeFormat"} {
		if !strings.Contains(jsText, required) {
			t.Fatalf("app.js missing expected %q integration", required)
		}
	}

	// Non-GET/HEAD methods on static UI paths return 405.
	respPost, _ := doJSONReq(t, hc, http.MethodPost, ts.URL+"/", "", nil, "")
	if respPost.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST / status = %d, want 405", respPost.StatusCode)
	}
	respHead, _ := doJSONReq(t, hc, http.MethodHead, ts.URL+"/assets/app.css", "", nil, "")
	if respHead.StatusCode != http.StatusOK {
		t.Fatalf("HEAD /assets/app.css status = %d, want 200", respHead.StatusCode)
	}

	// API endpoints remain protected by Bearer auth.
	respStats, _ := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/stats", "", nil, "")
	if respStats.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /api/v1/stats status = %d, want 401", respStats.StatusCode)
	}
}
