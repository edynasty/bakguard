package config

import (
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// RouteInput captures attributes of a candidate backup used to evaluate routing rules.
type RouteInput struct {
	Path           string
	ProjectName    string
	RetentionClass string
	Sensitive      bool
}

// RouteDecision describes where a backup should land and where it should replicate.
type RouteDecision struct {
	RuleID        string   `json:"rule_id,omitempty"`
	RuleName      string   `json:"rule_name,omitempty"`
	PrimaryTarget string   `json:"primary_target"`
	KeepLocalCopy bool     `json:"keep_local_copy"`
	ReplicateTo   []string `json:"replicate_to"`
}

// EffectivePrimaryTarget returns the configured default landing target ("local" when unset).
func (c *Config) EffectivePrimaryTarget() string {
	if c == nil {
		return "local"
	}
	t := strings.TrimSpace(c.Defaults.PrimaryTarget)
	if t == "" || strings.EqualFold(t, "local") {
		return "local"
	}
	return t
}

// KeepLocalCopyDefault returns whether backups keep a local blob copy by default (true when unset).
func (c *Config) KeepLocalCopyDefault() bool {
	if c == nil || c.Defaults.KeepLocalCopy == nil {
		return true
	}
	return *c.Defaults.KeepLocalCopy
}

// SetKeepLocalCopy updates Defaults.KeepLocalCopy explicitly.
func (c *Config) SetKeepLocalCopy(keep bool) {
	if c == nil {
		return
	}
	v := keep
	c.Defaults.KeepLocalCopy = &v
}

// ResolveRoute evaluates user-defined RoutingRules top-to-bottom (first enabled matching rule wins)
// and falls back to Defaults.PrimaryTarget / Defaults.KeepLocalCopy / Defaults.AutoSyncRemotes.
func (c *Config) ResolveRoute(in RouteInput) RouteDecision {
	if c != nil {
		for _, rule := range c.RoutingRules {
			if !rule.Enabled {
				continue
			}
			if !ruleMatches(rule, in) {
				continue
			}
			target := strings.TrimSpace(rule.Target)
			if target == "" || strings.EqualFold(target, "local") {
				target = "local"
			}
			keepLocal := rule.KeepLocalCopy
			if target == "local" {
				keepLocal = true
			}
			reps := dedupeTargets(rule.ReplicateTo, target)
			return RouteDecision{
				RuleID:        rule.ID,
				RuleName:      rule.Name,
				PrimaryTarget: target,
				KeepLocalCopy: keepLocal,
				ReplicateTo:   reps,
			}
		}
	}

	target := c.EffectivePrimaryTarget()
	keepLocal := c.KeepLocalCopyDefault()
	if target == "local" {
		keepLocal = true
	}
	var autoRemotes []string
	if c != nil {
		autoRemotes = c.Defaults.AutoSyncRemotes
	}
	return RouteDecision{
		PrimaryTarget: target,
		KeepLocalCopy: keepLocal,
		ReplicateTo:   dedupeTargets(autoRemotes, target),
	}
}

func ruleMatches(rule RoutingRule, in RouteInput) bool {
	if rule.SensitiveOnly && !in.Sensitive {
		return false
	}
	if cls := strings.TrimSpace(rule.RetentionClass); cls != "" {
		if !strings.EqualFold(cls, strings.TrimSpace(in.RetentionClass)) {
			return false
		}
	}
	if proj := strings.TrimSpace(rule.Project); proj != "" {
		inProj := strings.TrimSpace(in.ProjectName)
		if inProj == "" || !strings.EqualFold(proj, inProj) {
			// Also check if project name appears as a path segment when Git metadata isn't available.
			normPath := filepath.ToSlash(in.Path)
			seg := "/" + strings.ToLower(proj) + "/"
			if !strings.Contains(strings.ToLower(normPath), seg) &&
				!strings.HasSuffix(strings.ToLower(normPath), "/"+strings.ToLower(proj)) {
				return false
			}
		}
	}
	if glob := strings.TrimSpace(rule.PathGlob); glob != "" {
		if !matchPathGlob(glob, in.Path) {
			return false
		}
	}
	return true
}

func dedupeTargets(list []string, exclude string) []string {
	out := make([]string, 0, len(list))
	for _, raw := range list {
		v := strings.TrimSpace(raw)
		if v == "" || strings.EqualFold(v, "local") || v == exclude {
			continue
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// matchPathGlob supports standard *, ?, and recursive ** globs against normalized paths or basenames.
func matchPathGlob(pattern, targetPath string) bool {
	pat := filepath.ToSlash(strings.TrimSpace(pattern))
	p := filepath.ToSlash(strings.TrimSpace(targetPath))
	if pat == "" || p == "" {
		return false
	}
	if !strings.Contains(pat, "/") {
		if ok, _ := path.Match(pat, path.Base(p)); ok {
			return true
		}
	}
	re, err := globToRegexp(pat)
	if err != nil {
		ok, _ := path.Match(pat, p)
		return ok
	}
	return re.MatchString(p)
}

func globToRegexp(glob string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(glob); i++ {
		switch glob[i] {
		case '*':
			if i+1 < len(glob) && glob[i+1] == '*' {
				// Consume optional trailing slash after ** so **/foo matches both foo and a/b/foo.
				if i+2 < len(glob) && glob[i+2] == '/' {
					b.WriteString("(?:.*/)?")
					i += 2
				} else {
					b.WriteString(".*")
					i++
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(glob[i])))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}
