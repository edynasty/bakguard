package config

import (
	"maps"
	"net/url"
	"slices"
	"sort"
	"strings"
)

// RedactedPlaceholder is used to replace secret material in logs, errors, and
// sanitized config output.
const RedactedPlaceholder = "[REDACTED]"

// Redact replaces every non-empty secret value in text with RedactedPlaceholder.
func Redact(text string, secrets ...string) string {
	if text == "" || len(secrets) == 0 {
		return text
	}
	filtered := make([]string, 0, len(secrets))
	seen := make(map[string]struct{}, len(secrets))
	for _, s := range secrets {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		filtered = append(filtered, s)
	}
	sort.Slice(filtered, func(i, j int) bool {
		if len(filtered[i]) != len(filtered[j]) {
			return len(filtered[i]) > len(filtered[j])
		}
		return filtered[i] < filtered[j]
	})

	out := text
	for _, s := range filtered {
		out = strings.ReplaceAll(out, s, RedactedPlaceholder)
	}
	return out
}

// SanitizedCopy returns a deep copy of c with inline secrets stripped or
// replaced with RedactedPlaceholder.
func (c *Config) SanitizedCopy() *Config {
	if c == nil {
		return nil
	}
	cp := *c
	cp.Defaults.AutoSyncRemotes = slices.Clone(c.Defaults.AutoSyncRemotes)
	cp.Defaults.DefaultExcludes = slices.Clone(c.Defaults.DefaultExcludes)
	cp.Network.Proxy.URL = redactURLPassword(c.Network.Proxy.URL)

	if c.Remotes != nil {
		cp.Remotes = make([]RemoteConfig, len(c.Remotes))
		for i, r := range c.Remotes {
			rc := r
			if r.RetentionOverrides != nil {
				rc.RetentionOverrides = maps.Clone(r.RetentionOverrides)
			}
			if rc.ClientSecret != "" {
				rc.ClientSecret = RedactedPlaceholder
			}
			rc.ServerURL = redactURLPassword(rc.ServerURL)
			rc.Endpoint = redactURLPassword(rc.Endpoint)
			rc.Path = redactURLPassword(rc.Path)
			cp.Remotes[i] = rc
		}
	}
	return &cp
}

func redactURLPassword(raw string) string {
	if raw == "" || !strings.Contains(raw, "://") || !strings.Contains(raw, "@") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	if pass, ok := u.User.Password(); ok && pass != "" {
		redacted := Redact(raw, pass)
		if redacted != raw {
			return redacted
		}
		return u.Redacted()
	}
	return raw
}
