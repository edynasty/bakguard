package daemon

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/bakguard/internal/config"
)

const defaultProxyTestURL = "https://www.googleapis.com/generate_204"

type systemProxySnapshot struct {
	httpURL  string
	httpsURL string
	socksURL string
	noProxy  []string
	fetched  time.Time
}

// ProxyStatusInfo reports active proxy configuration alongside auto-detected system proxy values.
type ProxyStatusInfo struct {
	Proxy            config.ProxyConfig `json:"proxy"`
	DetectedHTTP     string             `json:"detected_http,omitempty"`
	DetectedHTTPS    string             `json:"detected_https,omitempty"`
	DetectedSOCKS    string             `json:"detected_socks,omitempty"`
	DetectedNoProxy  string             `json:"detected_no_proxy,omitempty"`
	EffectiveSummary string             `json:"effective_summary"`
}

// ProxyTestResult reports reachability and latency when probing a candidate proxy config.
type ProxyTestResult struct {
	OK             bool   `json:"ok"`
	LatencyMS      int64  `json:"latency_ms"`
	EffectiveProxy string `json:"effective_proxy"`
	StatusCode     int    `json:"status_code,omitempty"`
	TargetURL      string `json:"target_url"`
	Error          string `json:"error,omitempty"`
}

var (
	proxyHookOnce sync.Once
	proxyStateMu  sync.Mutex

	startupCaptured   bool
	startupHTTPProxy  string
	startupHTTPSProxy string
	startupAllProxy   string
	startupNoProxy    string

	activeProxyCfg = config.ProxyConfig{Mode: "system"}
	explicitlySet  bool
	cachedSysProxy systemProxySnapshot
)

func captureStartupProxyEnvLocked() {
	if startupCaptured {
		return
	}
	startupCaptured = true
	startupHTTPProxy = firstNonEmpty(os.Getenv("HTTP_PROXY"), os.Getenv("http_proxy"))
	startupHTTPSProxy = firstNonEmpty(os.Getenv("HTTPS_PROXY"), os.Getenv("https_proxy"))
	startupAllProxy = firstNonEmpty(os.Getenv("ALL_PROXY"), os.Getenv("all_proxy"))
	startupNoProxy = firstNonEmpty(os.Getenv("NO_PROXY"), os.Getenv("no_proxy"))
}

func installProxyHookLocked() {
	captureStartupProxyEnvLocked()
	proxyHookOnce.Do(func() {
		if tr, ok := http.DefaultTransport.(*http.Transport); ok {
			tr.Proxy = resolveRuntimeProxy
		}
	})
}

// ConfigureSystemProxy installs the dynamic runtime proxy resolver using "system" mode
// unless an explicit proxy config has already been applied.
func ConfigureSystemProxy() {
	proxyStateMu.Lock()
	installProxyHookLocked()
	if explicitlySet {
		proxyStateMu.Unlock()
		return
	}
	pc := activeProxyCfg
	proxyStateMu.Unlock()
	ApplyProxyConfig(pc)
}

// ApplyProxyConfig updates the active runtime proxy policy used by http.DefaultTransport
// and keeps process proxy env vars synchronized for child commands (such as rclone).
func ApplyProxyConfig(pc config.ProxyConfig) {
	norm := normalizeProxyConfig(pc)

	proxyStateMu.Lock()
	installProxyHookLocked()
	activeProxyCfg = norm
	explicitlySet = true
	snap := resolveEffectiveEnvSnapshotLocked(norm, true)
	proxyStateMu.Unlock()

	applyProxyEnv(snap)
}

func normalizeProxyConfig(pc config.ProxyConfig) config.ProxyConfig {
	mode := strings.ToLower(strings.TrimSpace(pc.Mode))
	switch mode {
	case "manual", "direct", "system":
	default:
		mode = "system"
	}
	return config.ProxyConfig{
		Mode:    mode,
		URL:     strings.TrimSpace(pc.URL),
		NoProxy: strings.TrimSpace(pc.NoProxy),
	}
}

func resolveEffectiveEnvSnapshotLocked(pc config.ProxyConfig, forceRefresh bool) systemProxySnapshot {
	switch pc.Mode {
	case "direct":
		return systemProxySnapshot{}
	case "manual":
		return systemProxySnapshot{
			httpURL:  pc.URL,
			httpsURL: pc.URL,
			socksURL: "",
			noProxy:  splitNoProxyList(pc.NoProxy),
		}
	default:
		if hasStartupProxyEnv() {
			return systemProxySnapshot{
				httpURL:  startupHTTPProxy,
				httpsURL: startupHTTPSProxy,
				socksURL: startupAllProxy,
				noProxy:  splitNoProxyList(startupNoProxy),
			}
		}
		if forceRefresh || time.Since(cachedSysProxy.fetched) >= 5*time.Second {
			snap := readSystemProxySnapshot()
			snap.fetched = time.Now()
			cachedSysProxy = snap
		}
		return cachedSysProxy
	}
}

func hasStartupProxyEnv() bool {
	return startupHTTPProxy != "" || startupHTTPSProxy != "" || startupAllProxy != ""
}

func resolveRuntimeProxy(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	host := req.URL.Hostname()
	if isLoopbackHost(host) {
		return nil, nil
	}
	proxyStateMu.Lock()
	pc := activeProxyCfg
	snap := resolveEffectiveEnvSnapshotLocked(pc, false)
	proxyStateMu.Unlock()

	return pickProxyForRequest(req, pc, snap)
}

func pickProxyForRequest(req *http.Request, pc config.ProxyConfig, snap systemProxySnapshot) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	host := req.URL.Hostname()
	if isLoopbackHost(host) {
		return nil, nil
	}
	if pc.Mode == "direct" {
		return nil, nil
	}
	if matchesNoProxy(host, snap.noProxy) {
		return nil, nil
	}
	var raw string
	switch strings.ToLower(req.URL.Scheme) {
	case "https":
		raw = firstNonEmpty(snap.httpsURL, snap.httpURL, snap.socksURL)
	case "http":
		raw = firstNonEmpty(snap.httpURL, snap.socksURL)
	default:
		raw = firstNonEmpty(snap.socksURL, snap.httpsURL, snap.httpURL)
	}
	if raw == "" {
		return nil, nil
	}
	return url.Parse(raw)
}

// GetProxyStatus returns the configured proxy policy plus detected OS/env proxy settings.
func GetProxyStatus(cfg *config.Config) ProxyStatusInfo {
	pc := normalizeProxyConfig(cfg.EffectiveProxy())

	proxyStateMu.Lock()
	captureStartupProxyEnvLocked()
	sys := readSystemProxySnapshot()
	if hasStartupProxyEnv() {
		sys.httpURL = firstNonEmpty(startupHTTPProxy, sys.httpURL)
		sys.httpsURL = firstNonEmpty(startupHTTPSProxy, sys.httpsURL)
		sys.socksURL = firstNonEmpty(startupAllProxy, sys.socksURL)
		if len(sys.noProxy) == 0 {
			sys.noProxy = splitNoProxyList(startupNoProxy)
		}
	}
	proxyStateMu.Unlock()

	summary := formatProxySummary(pc, sys)
	return ProxyStatusInfo{
		Proxy:            pc,
		DetectedHTTP:     sys.httpURL,
		DetectedHTTPS:    sys.httpsURL,
		DetectedSOCKS:    sys.socksURL,
		DetectedNoProxy:  strings.Join(sys.noProxy, ","),
		EffectiveSummary: summary,
	}
}

func formatProxySummary(pc config.ProxyConfig, sys systemProxySnapshot) string {
	switch pc.Mode {
	case "direct":
		return "direct"
	case "manual":
		if pc.URL != "" {
			return redactProxyURL(pc.URL)
		}
		return "direct"
	default:
		if p := firstNonEmpty(sys.httpsURL, sys.httpURL, sys.socksURL); p != "" {
			return redactProxyURL(p)
		}
		return "direct"
	}
}

// ValidateProxyConfig checks that mode and optional URL scheme are valid.
func ValidateProxyConfig(pc config.ProxyConfig) (config.ProxyConfig, error) {
	norm := normalizeProxyConfig(pc)
	if norm.Mode == "manual" {
		if norm.URL == "" {
			return norm, fmt.Errorf("proxy URL is required when mode is manual")
		}
		u, err := url.Parse(norm.URL)
		if err != nil {
			return norm, fmt.Errorf("invalid proxy URL: %w", err)
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "socks5", "socks5h":
		default:
			return norm, fmt.Errorf("unsupported proxy scheme %q (expected http, https, socks5, or socks5h)", u.Scheme)
		}
		if u.Host == "" {
			return norm, fmt.Errorf("proxy URL must include a host:port")
		}
	}
	return norm, nil
}

// TestProxyConnectivity probes targetURL (defaulting to Google's 204 endpoint) using an
// isolated http.Transport configured solely with the candidate proxy policy.
func TestProxyConnectivity(ctx context.Context, pc config.ProxyConfig, targetURL string) ProxyTestResult {
	target := strings.TrimSpace(targetURL)
	if target == "" {
		target = defaultProxyTestURL
	}
	norm, err := ValidateProxyConfig(pc)
	if err != nil {
		return ProxyTestResult{OK: false, TargetURL: target, Error: err.Error()}
	}

	proxyStateMu.Lock()
	captureStartupProxyEnvLocked()
	var snap systemProxySnapshot
	if norm.Mode == "system" {
		if hasStartupProxyEnv() {
			snap = systemProxySnapshot{
				httpURL:  startupHTTPProxy,
				httpsURL: startupHTTPSProxy,
				socksURL: startupAllProxy,
				noProxy:  splitNoProxyList(startupNoProxy),
			}
		} else {
			snap = readSystemProxySnapshot()
		}
	} else if norm.Mode == "manual" {
		snap = systemProxySnapshot{
			httpURL:  norm.URL,
			httpsURL: norm.URL,
			noProxy:  splitNoProxyList(norm.NoProxy),
		}
	}
	proxyStateMu.Unlock()

	effective := formatProxySummary(norm, snap)
	tr := &http.Transport{
		Proxy: func(req *http.Request) (*url.URL, error) {
			return pickProxyForRequest(req, norm, snap)
		},
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Transport: tr,
		Timeout:   10 * time.Second,
	}

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return ProxyTestResult{OK: false, EffectiveProxy: effective, TargetURL: target, Error: err.Error()}
	}

	start := time.Now()
	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		msg := err.Error()
		if norm.URL != "" {
			msg = config.Redact(msg, norm.URL)
		}
		return ProxyTestResult{
			OK:             false,
			LatencyMS:      latency,
			EffectiveProxy: effective,
			TargetURL:      target,
			Error:          msg,
		}
	}
	_ = resp.Body.Close()
	ok := resp.StatusCode >= 200 && resp.StatusCode < 400
	res := ProxyTestResult{
		OK:             ok,
		LatencyMS:      latency,
		EffectiveProxy: effective,
		StatusCode:     resp.StatusCode,
		TargetURL:      target,
	}
	if !ok {
		res.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	return res
}

func applyProxyEnv(snap systemProxySnapshot) {
	setOrUnsetEnv("HTTP_PROXY", snap.httpURL)
	setOrUnsetEnv("HTTPS_PROXY", snap.httpsURL)
	if snap.socksURL != "" {
		setOrUnsetEnv("ALL_PROXY", snap.socksURL)
	} else {
		setOrUnsetEnv("ALL_PROXY", "")
	}
	if len(snap.noProxy) > 0 {
		_ = os.Setenv("NO_PROXY", strings.Join(snap.noProxy, ","))
	} else {
		_ = os.Unsetenv("NO_PROXY")
	}
}

func setOrUnsetEnv(key, val string) {
	if val == "" {
		_ = os.Unsetenv(key)
		return
	}
	_ = os.Setenv(key, val)
}

func splitNoProxyList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if p != "" && p != "<local>" {
			out = append(out, p)
		}
	}
	return out
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" || h == "127.0.0.1" || h == "::1" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func matchesNoProxy(host string, rules []string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	ip := net.ParseIP(host)
	for _, rule := range rules {
		r := strings.ToLower(strings.TrimSpace(rule))
		if r == "" {
			continue
		}
		if r == host {
			return true
		}
		if strings.HasPrefix(r, "*.") {
			suffix := r[1:] // ".local"
			if strings.HasSuffix(host, suffix) || host == r[2:] {
				return true
			}
		} else if strings.HasPrefix(r, ".") {
			if strings.HasSuffix(host, r) || host == r[1:] {
				return true
			}
		}
		if ip != nil && strings.Contains(r, "/") {
			if _, ipNet, err := net.ParseCIDR(r); err == nil && ipNet.Contains(ip) {
				return true
			}
		}
	}
	return false
}

func redactProxyURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Redacted()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
