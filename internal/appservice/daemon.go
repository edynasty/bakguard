package appservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/daemon"
)

// SetDaemonEnabledRequest enables or disables the OS background sync daemon.
type SetDaemonEnabledRequest struct {
	Enabled         bool  `json:"enabled"`
	IntervalSeconds int   `json:"interval_seconds,omitempty"`
	Concurrency     int   `json:"concurrency,omitempty"`
	PullIndex       *bool `json:"pull_index,omitempty"`
}

// UpdateDaemonConfigRequest updates background sync daemon settings and reloads a live daemon.
type UpdateDaemonConfigRequest struct {
	IntervalSeconds int   `json:"interval_seconds,omitempty"`
	Concurrency     int   `json:"concurrency,omitempty"`
	PullIndex       *bool `json:"pull_index,omitempty"`
}

// DaemonLogsResponse returns the daemon log file path and trailing lines.
type DaemonLogsResponse struct {
	LogPath string `json:"log_path"`
	Content string `json:"content"`
}

func (s *Service) loadConfigOrDefault() (*config.Config, config.Paths, error) {
	paths, err := s.resolvePaths()
	if err != nil {
		return nil, config.Paths{}, err
	}
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return config.Default(paths), paths, nil
		}
		return nil, paths, err
	}
	return cfg, paths, nil
}

// GetDaemonStatus returns merged OS service registration and live Unix-socket daemon status.
func (s *Service) GetDaemonStatus(ctx context.Context) (*daemon.Status, error) {
	cfg, paths, err := s.loadConfigOrDefault()
	if err != nil {
		return nil, err
	}
	st := daemon.CombinedStatus(ctx, cfg, paths)
	if !st.Syncing {
		if cp := s.currentSyncProgress(); cp != nil {
			st.Syncing = true
			st.Progress = cp
		}
	}
	return &st, nil
}

// SetDaemonEnabled installs/starts or stops/uninstalls the OS-managed background daemon.
func (s *Service) SetDaemonEnabled(ctx context.Context, req SetDaemonEnabledRequest) (*daemon.Status, error) {
	s.opMu.Lock()
	cfg, paths, err := s.loadConfigOrDefault()
	if err != nil {
		s.opMu.Unlock()
		return nil, err
	}
	if req.IntervalSeconds > 0 {
		if req.IntervalSeconds < config.MinDaemonIntervalSeconds {
			req.IntervalSeconds = config.MinDaemonIntervalSeconds
		}
		cfg.Daemon.IntervalSeconds = req.IntervalSeconds
	}
	if req.Concurrency > 0 {
		if req.Concurrency > config.MaxDaemonConcurrency {
			req.Concurrency = config.MaxDaemonConcurrency
		}
		cfg.Daemon.Concurrency = req.Concurrency
	}
	if req.PullIndex != nil {
		v := *req.PullIndex
		cfg.Daemon.PullIndex = &v
	}
	// Persist daemon preferences when config file exists (or create config file cleanly if missing).
	if err := config.Save(paths.ConfigFile, cfg); err != nil {
		s.opMu.Unlock()
		return nil, fmt.Errorf("save daemon config: %w", err)
	}
	s.opMu.Unlock()

	sock := daemon.SocketPath(paths)
	if req.Enabled {
		if _, err := daemon.InstallService(ctx, daemon.InstallOptions{
			BinaryPath: daemon.ResolveDaemonBinary(),
			ConfigPath: expandTilde(s.configPath),
			LogPath:    daemon.DefaultLogPath(),
		}); err != nil {
			return nil, err
		}
		// Poll briefly until the newly launched daemon opens its Unix socket.
		deadline := time.Now().Add(3 * time.Second)
		client := daemon.NewClient(sock)
		for time.Now().Before(deadline) {
			probeCtx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
			live, probeErr := client.GetStatus(probeCtx)
			cancel()
			if probeErr == nil && live != nil && live.Running {
				break
			}
			time.Sleep(150 * time.Millisecond)
		}
	} else {
		if err := daemon.UninstallService(ctx); err != nil {
			return nil, err
		}
		// Give launchd/systemd a brief moment to terminate the process cleanly.
		deadline := time.Now().Add(1500 * time.Millisecond)
		client := daemon.NewClient(sock)
		for time.Now().Before(deadline) {
			probeCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
			_, probeErr := client.GetStatus(probeCtx)
			cancel()
			if probeErr != nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	st := daemon.CombinedStatus(ctx, cfg, paths)
	return &st, nil
}

// UpdateDaemonConfig persists new daemon sync settings and notifies a running daemon to reload.
func (s *Service) UpdateDaemonConfig(ctx context.Context, req UpdateDaemonConfigRequest) (*daemon.Status, error) {
	s.opMu.Lock()
	cfg, paths, err := s.loadConfigOrDefault()
	if err != nil {
		s.opMu.Unlock()
		return nil, err
	}
	if req.IntervalSeconds > 0 {
		if req.IntervalSeconds < config.MinDaemonIntervalSeconds {
			req.IntervalSeconds = config.MinDaemonIntervalSeconds
		}
		cfg.Daemon.IntervalSeconds = req.IntervalSeconds
	}
	if req.Concurrency > 0 {
		if req.Concurrency > config.MaxDaemonConcurrency {
			req.Concurrency = config.MaxDaemonConcurrency
		}
		cfg.Daemon.Concurrency = req.Concurrency
	}
	if req.PullIndex != nil {
		v := *req.PullIndex
		cfg.Daemon.PullIndex = &v
	}
	if err := config.Save(paths.ConfigFile, cfg); err != nil {
		s.opMu.Unlock()
		return nil, fmt.Errorf("save daemon config: %w", err)
	}
	s.opMu.Unlock()

	sock := daemon.SocketPath(paths)
	reloadCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	_, _ = daemon.NewClient(sock).Reload(reloadCtx)
	cancel()

	st := daemon.CombinedStatus(ctx, cfg, paths)
	return &st, nil
}

// TriggerDaemonSync asks the running background daemon to run an immediate sync pass.
func (s *Service) TriggerDaemonSync(ctx context.Context, remote string, wait bool) (*daemon.Status, error) {
	paths, err := s.resolvePaths()
	if err != nil {
		return nil, err
	}
	client := daemon.NewClient(daemon.SocketPath(paths))
	st, err := client.TriggerSync(ctx, daemon.TriggerRequest{
		Remote: strings.TrimSpace(remote),
		Wait:   wait,
	})
	if err != nil {
		return nil, err
	}
	st.Installed = daemon.IsServiceInstalled()
	return st, nil
}

// GetDaemonLogs returns recent log output from the background daemon log file.
func (s *Service) GetDaemonLogs(maxLines int) (*DaemonLogsResponse, error) {
	logPath := daemon.DefaultLogPath()
	content, err := daemon.ReadRecentLogs(logPath, maxLines)
	if err != nil {
		return nil, err
	}
	return &DaemonLogsResponse{
		LogPath: logPath,
		Content: content,
	}, nil
}

// ReloadDaemonConfig reads the latest effective daemon interval, pull_index flag, concurrency, and proxy from config.yaml.
func (s *Service) ReloadDaemonConfig() (int, bool, int, error) {
	cfg, _, err := s.loadConfigOrDefault()
	if err != nil {
		return config.DefaultDaemonIntervalSeconds, true, config.DefaultDaemonConcurrency, err
	}
	daemon.ApplyProxyConfig(cfg.EffectiveProxy())
	return cfg.EffectiveDaemonIntervalSeconds(), cfg.EffectiveDaemonPullIndex(), cfg.EffectiveDaemonConcurrency(), nil
}

// RunDaemonSyncOnce executes one background sync cycle (push unsynced local snapshots + optional remote index pull).
func (s *Service) RunDaemonSyncOnce(ctx context.Context, remote string, pullIndex bool) (string, error) {
	cfg, _, err := s.loadConfigOrDefault()
	if err != nil {
		return "", err
	}

	targets := resolveDaemonSyncTargets(cfg, remote)
	if len(targets) == 0 {
		return "no remote targets configured", nil
	}

	parts := make([]string, 0, len(targets))
	var errs []string
	offloaded := 0
	for _, name := range targets {
		pushed := 0
		pulledIdx := 0

		pushResp, pushErr := s.SyncConnector(ctx, SyncRequest{
			Remote:    name,
			Direction: "push",
		})
		if pushErr != nil {
			errs = append(errs, fmt.Sprintf("%s push: %v", name, pushErr))
		} else if pushResp != nil {
			for _, rep := range pushResp.Reports {
				pushed += len(rep.ManifestsSynced)
			}
			offloaded += len(pushResp.OffloadedIDs)
		}

		if pullIndex {
			pullResp, pullErr := s.SyncConnector(ctx, SyncRequest{
				Remote:    name,
				Direction: "pull",
				PullIndex: true,
			})
			if pullErr != nil {
				errs = append(errs, fmt.Sprintf("%s pull-index: %v", name, pullErr))
			} else if pullResp != nil {
				for _, rep := range pullResp.Reports {
					pulledIdx += len(rep.ManifestsSynced)
				}
			}
		}

		if pullIndex {
			parts = append(parts, fmt.Sprintf("%s: pushed %d, index +%d", name, pushed, pulledIdx))
		} else {
			parts = append(parts, fmt.Sprintf("%s: pushed %d", name, pushed))
		}
	}

	summary := strings.Join(parts, "; ")
	if offloaded > 0 {
		summary = fmt.Sprintf("%s, offloaded %d", summary, offloaded)
	}
	if len(errs) > 0 {
		return summary, errors.New(strings.Join(errs, "; "))
	}
	return summary, nil
}

// RunDaemonMigrate decodes and executes a MigrateLocationRequest inside the background daemon.
func (s *Service) RunDaemonMigrate(ctx context.Context, rawReq json.RawMessage) (string, error) {
	var req MigrateLocationRequest
	if err := json.Unmarshal(rawReq, &req); err != nil {
		return "", fmt.Errorf("decode migrate request: %w", err)
	}
	resp, err := s.MigrateLocation(ctx, req)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("migrated %d snapshots (%s -> %s)", resp.SnapshotsTransferred, resp.Source, resp.Destination), nil
}

func resolveDaemonSyncTargets(cfg *config.Config, explicitRemote string) []string {
	if explicitRemote = strings.TrimSpace(explicitRemote); explicitRemote != "" {
		if _, ok := cfg.GetRemote(explicitRemote); ok {
			return []string{explicitRemote}
		}
		return nil
	}
	seen := make(map[string]struct{})
	var targets []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || name == "local" {
			return
		}
		if _, ok := cfg.GetRemote(name); !ok {
			return
		}
		if _, dup := seen[name]; dup {
			return
		}
		seen[name] = struct{}{}
		targets = append(targets, name)
	}

	if primary := cfg.EffectivePrimaryTarget(); primary != "local" {
		add(primary)
	}
	for _, r := range cfg.Defaults.AutoSyncRemotes {
		add(r)
	}
	return targets
}
