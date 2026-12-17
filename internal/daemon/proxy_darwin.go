//go:build darwin

package daemon

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type darwinProxySnapshot struct {
	httpURL  string
	httpsURL string
	socksURL string
	noProxy  []string
	fetched  time.Time
}

var (
	darwinProxyOnce     sync.Once
	darwinProxyMu       sync.Mutex
	darwinProxyCached   darwinProxySnapshot
	darwinProxyExplicit bool
)

// ConfigureSystemProxy installs a dynamic macOS System Proxy resolver on http.DefaultTransport
// and keeps process proxy env vars synchronized for child commands (e.g. rclone).
// LaunchAgents and Finder-launched .app bundles do not inherit shell HTTP_PROXY/HTTPS_PROXY
// variables, so reading scutil --proxy dynamically ensures cloud drives work seamlessly
// whether Clash/Surge/Shadowrocket/corporate proxies are toggled on or off.
func ConfigureSystemProxy() {
	darwinProxyOnce.Do(func() {
		darwinProxyExplicit = hasExplicitProxyEnv()
		if !darwinProxyExplicit {
			_ = refreshDarwinProxyEnvLocked()
		}
		if tr, ok := http.DefaultTransport.(*http.Transport); ok {
			tr.Proxy = darwinDynamicProxy
		}
	})
}

func hasExplicitProxyEnv() bool {
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy"} {
		if strings.TrimSpace(os.Getenv(k)) != "" {
			return true
		}
	}
	return false
}

func darwinDynamicProxy(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	if darwinProxyExplicit {
		return http.ProxyFromEnvironment(req)
	}
	snap := getDarwinProxySnapshot()
	if matchesNoProxy(req.URL.Hostname(), snap.noProxy) {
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

func getDarwinProxySnapshot() darwinProxySnapshot {
	darwinProxyMu.Lock()
	defer darwinProxyMu.Unlock()
	if time.Since(darwinProxyCached.fetched) < 5*time.Second {
		return darwinProxyCached
	}
	return refreshDarwinProxyEnvLocked()
}

func refreshDarwinProxyEnvLocked() darwinProxySnapshot {
	out, err := exec.Command("/usr/sbin/scutil", "--proxy").Output()
	if err != nil {
		darwinProxyCached.fetched = time.Now()
		return darwinProxyCached
	}
	snap := parseScutilProxyOutput(string(out))
	snap.fetched = time.Now()
	darwinProxyCached = snap

	// Mirror live macOS system proxy into env so child processes (e.g. rclone) inherit it too.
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
	return snap
}

func setOrUnsetEnv(key, val string) {
	if val == "" {
		_ = os.Unsetenv(key)
		return
	}
	_ = os.Setenv(key, val)
}

func parseScutilProxyOutput(raw string) darwinProxySnapshot {
	kv := make(map[string]string)
	var exceptions []string
	inExceptions := false

	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "ExceptionsList : <array>") {
			inExceptions = true
			continue
		}
		if inExceptions {
			if trimmed == "}" {
				inExceptions = false
				continue
			}
			if _, val, ok := strings.Cut(trimmed, ":"); ok {
				entry := strings.TrimSpace(val)
				if entry != "" && entry != "<local>" {
					exceptions = append(exceptions, entry)
				}
			}
			continue
		}
		if k, v, ok := strings.Cut(trimmed, ":"); ok {
			kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}

	var snap darwinProxySnapshot
	snap.noProxy = exceptions
	if kv["HTTPEnable"] == "1" && kv["HTTPProxy"] != "" && kv["HTTPPort"] != "" {
		snap.httpURL = "http://" + net.JoinHostPort(kv["HTTPProxy"], kv["HTTPPort"])
	}
	if kv["HTTPSEnable"] == "1" && kv["HTTPSProxy"] != "" && kv["HTTPSPort"] != "" {
		snap.httpsURL = "http://" + net.JoinHostPort(kv["HTTPSProxy"], kv["HTTPSPort"])
	}
	if kv["SOCKSEnable"] == "1" && kv["SOCKSProxy"] != "" && kv["SOCKSPort"] != "" {
		snap.socksURL = "socks5://" + net.JoinHostPort(kv["SOCKSProxy"], kv["SOCKSPort"])
	}
	return snap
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

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
