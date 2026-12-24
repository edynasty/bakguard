package appservice

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/daemon"
	"github.com/edynasty/bakguard/internal/policy"
	"github.com/oklog/ulid/v2"
)

// SetDefaultRouting sets where Agent backups land by default and whether a local copy is kept.
func (s *Service) SetDefaultRouting(ctx context.Context, req DefaultRoutingRequest) (*OverviewResponse, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	cfg, paths, err := s.loadConfigAndPaths()
	if err != nil {
		return nil, err
	}

	target := strings.TrimSpace(req.PrimaryTarget)
	if target == "" || strings.EqualFold(target, "local") {
		target = "local"
	} else {
		if _, ok := cfg.GetRemote(target); !ok {
			return nil, fmt.Errorf("primary target %q is not a registered storage location", target)
		}
	}

	cfg.Defaults.PrimaryTarget = target
	if target == "local" {
		cfg.SetKeepLocalCopy(true)
	} else {
		cfg.SetKeepLocalCopy(req.KeepLocalCopy)
	}
	if req.AutoSyncRemotes != nil {
		valid := make([]string, 0, len(req.AutoSyncRemotes))
		for _, name := range req.AutoSyncRemotes {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if _, ok := cfg.GetRemote(name); ok {
				valid = append(valid, name)
			}
		}
		cfg.Defaults.AutoSyncRemotes = valid
	}
	if err := config.Save(paths.ConfigFile, cfg); err != nil {
		return nil, err
	}
	if target != "local" {
		daemon.NotifySyncAsync(paths, target)
	}
	return s.getOverviewLocked(ctx)
}

// SaveRoutingRule inserts or updates a user-defined backup routing rule.
func (s *Service) SaveRoutingRule(_ context.Context, rule config.RoutingRule) ([]config.RoutingRule, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	cfg, paths, err := s.loadConfigAndPaths()
	if err != nil {
		return nil, err
	}

	rule.Name = strings.TrimSpace(rule.Name)
	if rule.Name == "" {
		return nil, errors.New("rule name is required")
	}
	rule.Target = strings.TrimSpace(rule.Target)
	if rule.Target == "" || strings.EqualFold(rule.Target, "local") {
		rule.Target = "local"
		rule.KeepLocalCopy = true
	} else {
		if _, ok := cfg.GetRemote(rule.Target); !ok {
			return nil, fmt.Errorf("rule target %q is not a registered storage location", rule.Target)
		}
	}
	rule.PathGlob = strings.TrimSpace(rule.PathGlob)
	rule.Project = strings.TrimSpace(rule.Project)
	rule.RetentionClass = strings.TrimSpace(rule.RetentionClass)
	if rule.PathGlob == "" && rule.Project == "" && rule.RetentionClass == "" && !rule.SensitiveOnly {
		return nil, errors.New("specify at least one match condition (path glob, project, retention tier, or sensitive files)")
	}

	if strings.TrimSpace(rule.ID) == "" {
		rule.ID = "rule-" + strings.ToLower(ulid.Make().String()[:10])
	}

	updated := false
	for i := range cfg.RoutingRules {
		if cfg.RoutingRules[i].ID == rule.ID {
			cfg.RoutingRules[i] = rule
			updated = true
			break
		}
	}
	if !updated {
		cfg.RoutingRules = append(cfg.RoutingRules, rule)
	}

	if err := config.Save(paths.ConfigFile, cfg); err != nil {
		return nil, err
	}
	return nonNilRoutingRules(cfg.RoutingRules), nil
}

// DeleteRoutingRule removes a routing rule by ID.
func (s *Service) DeleteRoutingRule(_ context.Context, id string) ([]config.RoutingRule, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("rule id is required")
	}
	cfg, paths, err := s.loadConfigAndPaths()
	if err != nil {
		return nil, err
	}
	next := make([]config.RoutingRule, 0, len(cfg.RoutingRules))
	for _, r := range cfg.RoutingRules {
		if r.ID != id {
			next = append(next, r)
		}
	}
	cfg.RoutingRules = next
	if err := config.Save(paths.ConfigFile, cfg); err != nil {
		return nil, err
	}
	return nonNilRoutingRules(cfg.RoutingRules), nil
}

// EvaluateRoute previews which storage location a given path/class/sensitivity will land in.
func (s *Service) EvaluateRoute(_ context.Context, req EvaluateRouteRequest) (config.RouteDecision, error) {
	cfg, _, err := s.loadConfigAndPaths()
	if err != nil {
		return config.RouteDecision{}, err
	}
	p := expandTilde(strings.TrimSpace(req.Path))
	if p != "" && !filepath.IsAbs(p) {
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
	}
	in := config.RouteInput{
		Path:           p,
		ProjectName:    strings.TrimSpace(req.ProjectName),
		RetentionClass: strings.TrimSpace(req.RetentionClass),
		Sensitive:      req.Sensitive,
	}
	if in.RetentionClass == "" {
		in.RetentionClass = cfg.Defaults.RetentionClass
	}
	if p != "" {
		if chk, err := policy.Check(p, nil, time.Now()); err == nil && chk != nil {
			if !in.Sensitive {
				in.Sensitive = chk.Sensitive
			}
		}
	}
	return cfg.ResolveRoute(in), nil
}

func nonNilRoutingRules(in []config.RoutingRule) []config.RoutingRule {
	if in == nil {
		return []config.RoutingRule{}
	}
	out := make([]config.RoutingRule, len(in))
	copy(out, in)
	return out
}
