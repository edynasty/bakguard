package appservice

import (
	"context"
	"fmt"
	"time"

	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/daemon"
)

// GetNetworkProxy returns the configured proxy policy and auto-detected OS/env proxy status.
func (s *Service) GetNetworkProxy(_ context.Context) (*daemon.ProxyStatusInfo, error) {
	cfg, _, err := s.loadConfigOrDefault()
	if err != nil {
		return nil, err
	}
	info := daemon.GetProxyStatus(cfg)
	return &info, nil
}

// UpdateNetworkProxy validates, persists, and hot-applies outbound proxy configuration
// to both the current process and any running background daemon.
func (s *Service) UpdateNetworkProxy(ctx context.Context, req config.ProxyConfig) (*daemon.ProxyStatusInfo, error) {
	norm, err := daemon.ValidateProxyConfig(req)
	if err != nil {
		return nil, err
	}

	s.opMu.Lock()
	cfg, paths, err := s.loadConfigOrDefault()
	if err != nil {
		s.opMu.Unlock()
		return nil, err
	}
	cfg.Network.Proxy = norm
	if err := config.Save(paths.ConfigFile, cfg); err != nil {
		s.opMu.Unlock()
		return nil, fmt.Errorf("save proxy config: %w", err)
	}
	s.opMu.Unlock()

	daemon.ApplyProxyConfig(norm)

	// Best-effort hot reload on the running daemon over Unix socket.
	reloadCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	_, _ = daemon.NewClient(daemon.SocketPath(paths)).Reload(reloadCtx)
	cancel()

	info := daemon.GetProxyStatus(cfg)
	return &info, nil
}

// TestNetworkProxy tests outbound connectivity and latency with the candidate proxy config.
func (s *Service) TestNetworkProxy(ctx context.Context, req config.ProxyConfig) (*daemon.ProxyTestResult, error) {
	res := daemon.TestProxyConnectivity(ctx, req, "")
	return &res, nil
}
