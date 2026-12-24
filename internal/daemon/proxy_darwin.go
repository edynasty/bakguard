//go:build darwin

package daemon

import (
	"net"
	"os/exec"
	"strings"
)

func readSystemProxySnapshot() systemProxySnapshot {
	out, err := exec.Command("/usr/sbin/scutil", "--proxy").Output()
	if err != nil {
		return systemProxySnapshot{}
	}
	return parseScutilProxyOutput(string(out))
}

func parseScutilProxyOutput(raw string) systemProxySnapshot {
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

	var snap systemProxySnapshot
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
