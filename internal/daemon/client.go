package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/config"
)

// Client communicates with a running bakguard daemon over its local Unix domain socket.
type Client struct {
	socketPath string
	httpClient *http.Client
}

// NewClient creates a Unix-socket HTTP client targeting socketPath.
func NewClient(socketPath string) *Client {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
	return &Client{
		socketPath: socketPath,
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   15 * time.Second,
		},
	}
}

// GetStatus queries the live daemon process over the Unix socket.
func (c *Client) GetStatus(ctx context.Context) (*Status, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://bakguard.local/v1/status", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("daemon status HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var st Status
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return nil, err
	}
	return &st, nil
}

// TriggerSync asks the running daemon to execute an immediate sync pass.
func (c *Client) TriggerSync(ctx context.Context, tr TriggerRequest) (*Status, error) {
	payload, err := json.Marshal(tr)
	if err != nil {
		return nil, err
	}
	url := "http://bakguard.local/v1/trigger"
	if tr.Wait {
		url += "?wait=1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := c.httpClient
	if tr.Wait {
		// Allow long-running synchronous waits when caller explicitly passes --wait.
		cp := *c.httpClient
		cp.Timeout = 10 * time.Minute
		client = &cp
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("daemon trigger HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var st Status
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return nil, err
	}
	return &st, nil
}

// StartMigrate delegates a cross-location migration payload to the running daemon asynchronously.
func (c *Client) StartMigrate(ctx context.Context, reqPayload any) (*Status, error) {
	payload, err := json.Marshal(reqPayload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://bakguard.local/v1/migrate", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("daemon migrate HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var st Status
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return nil, err
	}
	return &st, nil
}

// Reload tells a running daemon to re-read config.yaml (interval, remotes, pull_index).
func (c *Client) Reload(ctx context.Context) (*Status, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://bakguard.local/v1/reload", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("daemon reload HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var st Status
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return nil, err
	}
	return &st, nil
}

// NotifySyncAsync sends a best-effort, non-blocking sync nudge to the running daemon
// over its local Unix socket (bounded to 350ms so CLI commands never stall).
func NotifySyncAsync(paths config.Paths, remote string) {
	sock := SocketPath(paths)
	if _, err := os.Stat(sock); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 350*time.Millisecond)
	defer cancel()
	_, _ = NewClient(sock).TriggerSync(ctx, TriggerRequest{
		Remote: strings.TrimSpace(remote),
		Wait:   false,
	})
}

// CombinedStatus merges OS service registration state with a live Unix-socket probe.
func CombinedStatus(ctx context.Context, cfg *config.Config, paths config.Paths) Status {
	sock := SocketPath(paths)
	st := Status{
		Installed:       IsServiceInstalled(),
		Running:         false,
		BinaryPath:      ResolveDaemonBinary(),
		ServicePath:     ServiceFilePath(),
		SocketPath:      sock,
		LogPath:         DefaultLogPath(),
		IntervalSeconds: cfg.EffectiveDaemonIntervalSeconds(),
		Concurrency:     cfg.EffectiveDaemonConcurrency(),
		PullIndex:       cfg.EffectiveDaemonPullIndex(),
	}

	probeCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	if live, err := NewClient(sock).GetStatus(probeCtx); err == nil && live != nil {
		live.Installed = st.Installed
		if live.ServicePath == "" {
			live.ServicePath = st.ServicePath
		}
		if live.LogPath == "" {
			live.LogPath = st.LogPath
		}
		return *live
	}
	return st
}

// ResolveDaemonBinary chooses the best headless bakguard CLI binary for LaunchAgent / systemd.
// Prefers standalone CLI binaries (lower memory, no AppKit/WebView linkage) and falls back to os.Executable().
func ResolveDaemonBinary() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates := []string{
			filepath.Join(home, "go", "bin", "bakguard"),
			"/opt/homebrew/bin/bakguard",
			"/usr/local/bin/bakguard",
		}
		for _, p := range candidates {
			if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				return p
			}
		}
	}
	if lp, err := exec.LookPath("bakguard"); err == nil && lp != "" {
		if abs, err := filepath.Abs(lp); err == nil {
			return abs
		}
		return lp
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		return exe
	}
	return "bakguard"
}

// ReadRecentLogs returns up to maxLines trailing lines from the daemon log file.
func ReadRecentLogs(logPath string, maxLines int) (string, error) {
	if logPath == "" {
		logPath = DefaultLogPath()
	}
	if maxLines <= 0 {
		maxLines = 80
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n"), nil
}
