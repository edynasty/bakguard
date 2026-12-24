package daemon

import (
	"net/http"
	"testing"

	"github.com/edynasty/bakguard/internal/config"
)

func TestPickProxyForRequestModes(t *testing.T) {
	reqGoogle, _ := http.NewRequest(http.MethodGet, "https://www.googleapis.com/drive/v3/files", nil)
	reqLocal, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8080/health", nil)
	reqLAN, _ := http.NewRequest(http.MethodGet, "https://nas.local/dav", nil)

	// 1. Direct mode bypasses any proxy snapshot.
	sys := systemProxySnapshot{httpURL: "http://127.0.0.1:7897", httpsURL: "http://127.0.0.1:7897"}
	if u, err := pickProxyForRequest(reqGoogle, config.ProxyConfig{Mode: "direct"}, sys); err != nil || u != nil {
		t.Fatalf("direct mode = (%v, %v), want (nil, nil)", u, err)
	}

	// 2. Manual mode proxies external hosts and respects loopback + no_proxy.
	manualPC := config.ProxyConfig{Mode: "manual", URL: "socks5://127.0.0.1:1080", NoProxy: "*.local,192.168.0.0/16"}
	manualSnap := systemProxySnapshot{httpURL: manualPC.URL, httpsURL: manualPC.URL, noProxy: splitNoProxyList(manualPC.NoProxy)}
	if u, err := pickProxyForRequest(reqGoogle, manualPC, manualSnap); err != nil || u == nil || u.String() != "socks5://127.0.0.1:1080" {
		t.Fatalf("manual external = (%v, %v), want socks5://127.0.0.1:1080", u, err)
	}
	if u, err := pickProxyForRequest(reqLocal, manualPC, manualSnap); err != nil || u != nil {
		t.Fatalf("manual loopback = (%v, %v), want (nil, nil)", u, err)
	}
	if u, err := pickProxyForRequest(reqLAN, manualPC, manualSnap); err != nil || u != nil {
		t.Fatalf("manual no_proxy = (%v, %v), want (nil, nil)", u, err)
	}

	// 3. ValidateProxyConfig rejects bad schemes / empty manual URL.
	if _, err := ValidateProxyConfig(config.ProxyConfig{Mode: "manual"}); err == nil {
		t.Fatal("expected error for empty manual proxy URL")
	}
	if _, err := ValidateProxyConfig(config.ProxyConfig{Mode: "manual", URL: "ftp://127.0.0.1:21"}); err == nil {
		t.Fatal("expected error for unsupported proxy scheme")
	}
	if norm, err := ValidateProxyConfig(config.ProxyConfig{Mode: "manual", URL: "http://127.0.0.1:7897"}); err != nil || norm.Mode != "manual" {
		t.Fatalf("expected valid manual http proxy, got (%+v, %v)", norm, err)
	}
}
