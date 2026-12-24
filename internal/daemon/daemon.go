package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/syncer"
)

type progressReporterKey struct{}
type statsReporterKey struct{}

// WithProgressReporter attaches a live sync progress callback to ctx.
func WithProgressReporter(ctx context.Context, fn func(syncer.ProgressSnapshot)) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, progressReporterKey{}, fn)
}

// ReportProgress forwards a progress snapshot to the reporter attached to ctx, if any.
func ReportProgress(ctx context.Context, ps syncer.ProgressSnapshot) {
	if ctx == nil {
		return
	}
	if fn, ok := ctx.Value(progressReporterKey{}).(func(syncer.ProgressSnapshot)); ok && fn != nil {
		fn(ps)
	}
}

// WithStatsReporter attaches a transfer stats callback to ctx.
func WithStatsReporter(ctx context.Context, fn func(syncer.TransferStats)) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, statsReporterKey{}, fn)
}

// ReportTransferStats forwards completed transfer statistics to the reporter attached to ctx, if any.
func ReportTransferStats(ctx context.Context, ts syncer.TransferStats) {
	if ctx == nil {
		return
	}
	if fn, ok := ctx.Value(statsReporterKey{}).(func(syncer.TransferStats)); ok && fn != nil {
		fn(ts)
	}
}

// ServiceLabel is the canonical macOS LaunchAgent / systemd service identifier.
const ServiceLabel = "com.edynasty.bakguard.daemon"

// Status describes both OS service registration and live runtime state of the background daemon.
type Status struct {
	Installed       bool      `json:"installed"`
	Running         bool      `json:"running"`
	PID             int       `json:"pid,omitempty"`
	BinaryPath      string    `json:"binary_path,omitempty"`
	ServicePath     string    `json:"service_path,omitempty"`
	SocketPath      string    `json:"socket_path"`
	LogPath         string    `json:"log_path"`
	IntervalSeconds int                      `json:"interval_seconds"`
	Concurrency     int                      `json:"concurrency"`
	PullIndex       bool                     `json:"pull_index"`
	Syncing         bool                     `json:"syncing"`
	ActiveTask      string                   `json:"active_task,omitempty"`
	Progress        *syncer.ProgressSnapshot `json:"progress,omitempty"`
	LastStats       *syncer.TransferStats    `json:"last_stats,omitempty"`
	StartedAt       time.Time                `json:"started_at,omitempty"`
	LastSyncAt      time.Time `json:"last_sync_at,omitempty"`
	LastSyncOK      bool      `json:"last_sync_ok"`
	LastSyncSummary string    `json:"last_sync_summary,omitempty"`
	LastError       string    `json:"last_error,omitempty"`
	NextSyncAt      time.Time `json:"next_sync_at,omitempty"`
}

// TriggerRequest requests an immediate background sync run over the Unix socket.
type TriggerRequest struct {
	Remote    string `json:"remote,omitempty"`
	PullIndex *bool  `json:"pull_index,omitempty"`
	Wait      bool   `json:"wait,omitempty"`
}

// SyncFunc executes one background sync pass and returns a human-readable summary.
type SyncFunc func(ctx context.Context, remote string, pullIndex bool) (string, error)

// MigrateFunc executes a background location migration from raw JSON request bytes.
type MigrateFunc func(ctx context.Context, rawReq json.RawMessage) (string, error)

// ConfigReloadFunc reloads the effective daemon interval, pull_index flag, and concurrency from config.yaml.
type ConfigReloadFunc func() (intervalSeconds int, pullIndex bool, concurrency int, err error)

// RunnerOptions configures a headless background sync daemon instance.
type RunnerOptions struct {
	SocketPath      string
	LogPath         string
	ServicePath     string
	BinaryPath      string
	IntervalSeconds int
	Concurrency     int
	PullIndex       bool
	SyncFn          SyncFunc
	MigrateFn       MigrateFunc
	ReloadFn        ConfigReloadFunc
	Logger          *log.Logger
	SkipInitialSync bool
}

// Runner owns the Unix-socket IPC server and periodic background sync loop.
type Runner struct {
	opts     RunnerOptions
	logger   *log.Logger
	listener net.Listener
	server   *http.Server

	mu         sync.RWMutex
	status     Status
	syncMu     sync.Mutex
	reloadCh   chan struct{}
	runCtx     context.Context
	cancelRoot context.CancelFunc
}

// SocketPath returns the per-user Unix domain socket path for BakGuard's background daemon.
func SocketPath(paths config.Paths) string {
	return filepath.Join(paths.DataDir, "daemon.sock")
}

// DefaultLogPath returns the platform-native log file path for the background daemon.
func DefaultLogPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "bakguard-daemon.log")
	}
	return platformLogPath(home)
}

// NewRunner constructs a new background daemon Runner.
func NewRunner(opts RunnerOptions) (*Runner, error) {
	if strings.TrimSpace(opts.SocketPath) == "" {
		return nil, errors.New("daemon: socket path is required")
	}
	if opts.SyncFn == nil {
		return nil, errors.New("daemon: SyncFn is required")
	}
	if opts.IntervalSeconds < config.MinDaemonIntervalSeconds {
		if opts.IntervalSeconds <= 0 {
			opts.IntervalSeconds = config.DefaultDaemonIntervalSeconds
		} else {
			opts.IntervalSeconds = config.MinDaemonIntervalSeconds
		}
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = config.DefaultDaemonConcurrency
	} else if opts.Concurrency > config.MaxDaemonConcurrency {
		opts.Concurrency = config.MaxDaemonConcurrency
	}
	if opts.LogPath == "" {
		opts.LogPath = DefaultLogPath()
	}
	if opts.BinaryPath == "" {
		if exe, err := os.Executable(); err == nil {
			opts.BinaryPath = exe
		}
	}
	logger := opts.Logger
	if logger == nil {
		logger = log.New(os.Stderr, "[bakguard-daemon] ", log.LstdFlags)
	}

	now := time.Now().UTC()
	r := &Runner{
		opts:     opts,
		logger:   logger,
		reloadCh: make(chan struct{}, 1),
		status: Status{
			Installed:       IsServiceInstalled(),
			Running:         true,
			PID:             os.Getpid(),
			BinaryPath:      opts.BinaryPath,
			ServicePath:     opts.ServicePath,
			SocketPath:      opts.SocketPath,
			LogPath:         opts.LogPath,
			IntervalSeconds: opts.IntervalSeconds,
			Concurrency:     opts.Concurrency,
			PullIndex:       opts.PullIndex,
			StartedAt:       now,
			NextSyncAt:      now.Add(time.Duration(opts.IntervalSeconds) * time.Second),
		},
	}
	return r, nil
}

// Run binds the Unix domain socket, starts the periodic sync loop, and blocks until ctx is canceled.
func (r *Runner) Run(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Dir(r.opts.SocketPath), 0o700); err != nil {
		return fmt.Errorf("daemon: create socket dir: %w", err)
	}

	// Guard against duplicate daemon instances while recovering cleanly from stale sockets.
	if _, err := os.Stat(r.opts.SocketPath); err == nil {
		probeCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
		existing, probeErr := NewClient(r.opts.SocketPath).GetStatus(probeCtx)
		cancel()
		if probeErr == nil && existing != nil && existing.Running {
			return fmt.Errorf("bakguard daemon is already running (pid=%d, socket=%s)", existing.PID, r.opts.SocketPath)
		}
		_ = os.Remove(r.opts.SocketPath)
	}

	ln, err := net.Listen("unix", r.opts.SocketPath)
	if err != nil {
		return fmt.Errorf("daemon: listen unix %q: %w", r.opts.SocketPath, err)
	}
	_ = os.Chmod(r.opts.SocketPath, 0o600)
	r.listener = ln

	runCtx, cancel := context.WithCancel(ctx)
	r.mu.Lock()
	r.runCtx = runCtx
	r.cancelRoot = cancel
	r.mu.Unlock()
	defer func() {
		cancel()
		_ = ln.Close()
		_ = os.Remove(r.opts.SocketPath)
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/status", r.handleStatus)
	mux.HandleFunc("/v1/trigger", r.handleTrigger)
	mux.HandleFunc("/v1/migrate", r.handleMigrate)
	mux.HandleFunc("/v1/reload", r.handleReload)

	r.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if srvErr := r.server.Serve(ln); srvErr != nil && !errors.Is(srvErr, http.ErrServerClosed) {
			errCh <- srvErr
		}
		close(errCh)
	}()

	r.logger.Printf("started pid=%d socket=%s interval=%ds pull_index=%v",
		os.Getpid(), r.opts.SocketPath, r.opts.IntervalSeconds, r.opts.PullIndex)

	if !r.opts.SkipInitialSync {
		go func() {
			// Short grace delay after launchd boot so network/keychain settles cleanly.
			select {
			case <-time.After(3 * time.Second):
				r.executeSync(runCtx, "", r.currentPullIndex(), "startup-sync")
			case <-runCtx.Done():
			}
		}()
	}

	loopDone := make(chan struct{})
	go func() {
		defer close(loopDone)
		r.syncLoop(runCtx)
	}()

	var runErr error
	select {
	case <-ctx.Done():
		r.logger.Printf("shutting down (context canceled)")
	case srvErr := <-errCh:
		runErr = srvErr
	}

	cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	_ = r.server.Shutdown(shutdownCtx)
	<-loopDone
	r.logger.Printf("stopped cleanly")
	return runErr
}

func (r *Runner) currentInterval() time.Duration {
	r.mu.RLock()
	secs := r.status.IntervalSeconds
	r.mu.RUnlock()
	if secs < config.MinDaemonIntervalSeconds {
		secs = config.DefaultDaemonIntervalSeconds
	}
	return time.Duration(secs) * time.Second
}

func (r *Runner) currentPullIndex() bool {
	r.mu.RLock()
	v := r.status.PullIndex
	r.mu.RUnlock()
	return v
}

func (r *Runner) syncLoop(ctx context.Context) {
	interval := r.currentInterval()
	timer := time.NewTimer(interval)
	defer timer.Stop()

	r.mu.Lock()
	r.status.NextSyncAt = time.Now().UTC().Add(interval)
	r.mu.Unlock()

	for {
		select {
		case <-ctx.Done():
			return
		case <-r.reloadCh:
			interval = r.currentInterval()
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(interval)
			r.mu.Lock()
			r.status.NextSyncAt = time.Now().UTC().Add(interval)
			r.mu.Unlock()
			r.logger.Printf("reloaded config interval=%s pull_index=%v", interval, r.currentPullIndex())
		case <-timer.C:
			r.executeSync(ctx, "", r.currentPullIndex(), "scheduled-sync")
			interval = r.currentInterval()
			timer.Reset(interval)
			r.mu.Lock()
			r.status.NextSyncAt = time.Now().UTC().Add(interval)
			r.mu.Unlock()
		}
	}
}

func (r *Runner) executeSync(ctx context.Context, remote string, pullIndex bool, taskName string) {
	// Coalesce overlapping background sync triggers cleanly without dropping explicit waits.
	r.syncMu.Lock()
	defer r.syncMu.Unlock()

	if ctx.Err() != nil {
		return
	}

	r.mu.Lock()
	r.status.Syncing = true
	r.status.ActiveTask = taskName
	r.status.Progress = nil
	r.mu.Unlock()

	r.logger.Printf("task=%s remote=%q pull_index=%v started", taskName, remote, pullIndex)
	var reportedStats *syncer.TransferStats
	syncCtx := WithProgressReporter(ctx, func(ps syncer.ProgressSnapshot) {
		r.SetProgress(&ps)
	})
	syncCtx = WithStatsReporter(syncCtx, func(ts syncer.TransferStats) {
		cp := ts
		reportedStats = &cp
	})
	summary, err := r.opts.SyncFn(syncCtx, remote, pullIndex)
	finished := time.Now().UTC()

	r.mu.Lock()
	r.status.Syncing = false
	r.status.ActiveTask = ""
	r.status.Progress = nil
	r.status.LastSyncAt = finished
	if reportedStats != nil {
		r.status.LastStats = reportedStats
	}
	if err != nil {
		r.status.LastSyncOK = false
		r.status.LastError = err.Error()
		r.logger.Printf("task=%s failed: %v", taskName, err)
	} else {
		r.status.LastSyncOK = true
		r.status.LastError = ""
		r.status.LastSyncSummary = summary
		r.logger.Printf("task=%s ok: %s", taskName, summary)
	}
	r.mu.Unlock()
}

func (r *Runner) executeMigrate(ctx context.Context, rawReq json.RawMessage) {
	r.syncMu.Lock()
	defer r.syncMu.Unlock()

	if ctx.Err() != nil || r.opts.MigrateFn == nil {
		return
	}

	r.mu.Lock()
	r.status.Syncing = true
	r.status.ActiveTask = "migrate"
	r.status.Progress = nil
	r.mu.Unlock()

	r.logger.Printf("task=migrate started")
	summary, err := r.opts.MigrateFn(ctx, rawReq)
	finished := time.Now().UTC()

	r.mu.Lock()
	r.status.Syncing = false
	r.status.ActiveTask = ""
	r.status.Progress = nil
	r.status.LastSyncAt = finished
	if err != nil {
		r.status.LastSyncOK = false
		r.status.LastError = err.Error()
		r.logger.Printf("task=migrate failed: %v", err)
	} else {
		r.status.LastSyncOK = true
		r.status.LastError = ""
		r.status.LastSyncSummary = summary
		r.logger.Printf("task=migrate ok: %s", summary)
	}
	r.mu.Unlock()
}

// SetProgress updates (or clears when nil) the live sync progress snapshot reported by /v1/status.
func (r *Runner) SetProgress(ps *syncer.ProgressSnapshot) {
	r.mu.Lock()
	r.status.Progress = ps.Clone()
	r.mu.Unlock()
}

func (r *Runner) snapshotStatus() Status {
	r.mu.RLock()
	st := r.status
	st.Progress = r.status.Progress.Clone()
	r.mu.RUnlock()
	st.Installed = IsServiceInstalled()
	return st
}

func (r *Runner) handleStatus(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSONResponse(w, http.StatusOK, r.snapshotStatus())
}

func (r *Runner) handleTrigger(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body TriggerRequest
	if req.Body != nil {
		_ = json.NewDecoder(io.LimitReader(req.Body, 1<<20)).Decode(&body)
	}
	pullIndex := r.currentPullIndex()
	if body.PullIndex != nil {
		pullIndex = *body.PullIndex
	}
	wait := body.Wait || req.URL.Query().Get("wait") == "1"
	if wait {
		r.executeSync(req.Context(), strings.TrimSpace(body.Remote), pullIndex, "manual-sync")
		writeJSONResponse(w, http.StatusOK, r.snapshotStatus())
		return
	}
	r.mu.RLock()
	bgCtx := r.runCtx
	r.mu.RUnlock()
	if bgCtx == nil {
		bgCtx = context.Background()
	}
	go r.executeSync(bgCtx, strings.TrimSpace(body.Remote), pullIndex, "manual-sync")
	writeJSONResponse(w, http.StatusAccepted, r.snapshotStatus())
}

func (r *Runner) handleMigrate(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.opts.MigrateFn == nil {
		http.Error(w, "migrate handler not configured", http.StatusNotImplemented)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(req.Body, 2<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	r.mu.RLock()
	bgCtx := r.runCtx
	r.mu.RUnlock()
	if bgCtx == nil {
		bgCtx = context.Background()
	}
	go r.executeMigrate(bgCtx, json.RawMessage(raw))
	writeJSONResponse(w, http.StatusAccepted, r.snapshotStatus())
}

func (r *Runner) handleReload(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.opts.ReloadFn != nil {
		secs, pullIdx, conc, err := r.opts.ReloadFn()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if secs < config.MinDaemonIntervalSeconds {
			secs = config.DefaultDaemonIntervalSeconds
		}
		if conc <= 0 {
			conc = config.DefaultDaemonConcurrency
		} else if conc > config.MaxDaemonConcurrency {
			conc = config.MaxDaemonConcurrency
		}
		r.mu.Lock()
		r.status.IntervalSeconds = secs
		r.status.PullIndex = pullIdx
		r.status.Concurrency = conc
		r.mu.Unlock()
		select {
		case r.reloadCh <- struct{}{}:
		default:
		}
	}
	writeJSONResponse(w, http.StatusOK, r.snapshotStatus())
}

func writeJSONResponse(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
