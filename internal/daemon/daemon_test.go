package daemon

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func tempSocketPath(t *testing.T) string {
	t.Helper()
	// macOS caps sockaddr_un.sun_path at 104 bytes; keep test socket paths short under /tmp.
	dir, err := os.MkdirTemp("/tmp", "bkgd-")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "d.sock")
}

func waitForDaemonSocket(t *testing.T, sock string) *Status {
	t.Helper()
	client := NewClient(sock)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		st, err := client.GetStatus(ctx)
		cancel()
		if err == nil && st != nil && st.Running {
			return st
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("daemon socket %q did not become ready in time", sock)
	return nil
}

func TestRunnerLifecycleTriggerReloadAndDuplicateGuard(t *testing.T) {
	sock := tempSocketPath(t)
	var syncCalls atomic.Int32
	var reloadInterval atomic.Int32
	reloadInterval.Store(600)

	runner, err := NewRunner(RunnerOptions{
		SocketPath:      sock,
		IntervalSeconds: 300,
		PullIndex:       true,
		SkipInitialSync: true,
		Logger:          log.New(io.Discard, "", 0),
		SyncFn: func(ctx context.Context, remote string, pullIndex bool) (string, error) {
			n := syncCalls.Add(1)
			if remote == "" {
				remote = "all"
			}
			return "synced " + remote + " #" + string(rune('0'+n)), nil
		},
		MigrateFn: func(ctx context.Context, rawReq json.RawMessage) (string, error) {
			return "migrated ok", nil
		},
		ReloadFn: func() (int, bool, int, error) {
			return int(reloadInterval.Load()), false, 8, nil
		},
	})
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runner.Run(ctx)
	}()

	st := waitForDaemonSocket(t, sock)
	if !st.Running || st.PID != os.Getpid() || st.IntervalSeconds != 300 || !st.PullIndex {
		t.Fatalf("unexpected initial status: %+v", st)
	}

	// Duplicate runner on the same socket must be rejected cleanly.
	dup, err := NewRunner(RunnerOptions{
		SocketPath:      sock,
		IntervalSeconds: 300,
		SkipInitialSync: true,
		Logger:          log.New(io.Discard, "", 0),
		SyncFn: func(ctx context.Context, remote string, pullIndex bool) (string, error) {
			return "", nil
		},
	})
	if err != nil {
		t.Fatalf("NewRunner(dup): %v", err)
	}
	if dupErr := dup.Run(context.Background()); dupErr == nil || !strings.Contains(dupErr.Error(), "already running") {
		t.Fatalf("expected duplicate daemon error, got: %v", dupErr)
	}

	// Trigger synchronous sync via IPC client.
	client := NewClient(sock)
	afterSync, err := client.TriggerSync(context.Background(), TriggerRequest{
		Remote: "google-drive",
		Wait:   true,
	})
	if err != nil {
		t.Fatalf("TriggerSync: %v", err)
	}
	if !afterSync.LastSyncOK || afterSync.LastSyncAt.IsZero() || !strings.Contains(afterSync.LastSyncSummary, "google-drive") {
		t.Fatalf("unexpected status after trigger: %+v", afterSync)
	}
	if syncCalls.Load() != 1 {
		t.Fatalf("expected 1 sync call, got %d", syncCalls.Load())
	}

	// Reload config interval & pull_index dynamically.
	afterReload, err := client.Reload(context.Background())
	if err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if afterReload.IntervalSeconds != 600 || afterReload.PullIndex || afterReload.Concurrency != 8 {
		t.Fatalf("expected reloaded interval=600 pull_index=false concurrency=8, got: %+v", afterReload)
	}

	cancel()
	select {
	case runErr := <-done:
		if runErr != nil {
			t.Fatalf("runner exited with error: %v", runErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runner did not shut down in time")
	}

	if _, statErr := os.Stat(sock); !os.IsNotExist(statErr) {
		t.Fatalf("expected socket to be removed on clean shutdown, statErr=%v", statErr)
	}
}

func TestRunnerRecoversFromStaleSocket(t *testing.T) {
	sock := tempSocketPath(t)
	// Create a stale listening socket and close its listener without unlinking.
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("create stale unix socket: %v", err)
	}
	_ = ln.Close()
	// Recreate a dead placeholder file at sock path so os.Stat succeeds.
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatalf("write stale socket placeholder: %v", err)
	}

	runner, err := NewRunner(RunnerOptions{
		SocketPath:      sock,
		IntervalSeconds: 300,
		SkipInitialSync: true,
		Logger:          log.New(io.Discard, "", 0),
		SyncFn: func(ctx context.Context, remote string, pullIndex bool) (string, error) {
			return "ok", nil
		},
	})
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx) }()

	st := waitForDaemonSocket(t, sock)
	if !st.Running {
		t.Fatalf("expected runner to recover stale socket, status=%+v", st)
	}
	cancel()
	<-done
}

func TestReadRecentLogs(t *testing.T) {
	p := filepath.Join(t.TempDir(), "daemon.log")
	content := "line1\nline2\nline3\nline4\n"
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("write log: %v", err)
	}
	got, err := ReadRecentLogs(p, 2)
	if err != nil {
		t.Fatalf("ReadRecentLogs: %v", err)
	}
	if got != "line3\nline4" {
		t.Fatalf("expected last 2 lines, got %q", got)
	}
}

func TestLaunchAgentPlistValidity(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin-only launchd plist test")
	}
	plist, err := RenderLaunchAgentPlist(InstallOptions{
		BinaryPath: "/Users/test/go/bin/bakguard",
		LogPath:    "/Users/test/Library/Logs/BakGuard/daemon.log",
	})
	if err != nil {
		t.Fatalf("RenderLaunchAgentPlist: %v", err)
	}
	// Verify well-formed XML.
	dec := xml.NewDecoder(strings.NewReader(plist))
	for {
		if _, err := dec.Token(); err != nil {
			if err == io.EOF {
				break
			}
			t.Fatalf("plist XML parse error: %v\n%s", err, plist)
		}
	}
	for _, want := range []string{
		ServiceLabel,
		"/Users/test/go/bin/bakguard",
		"<string>daemon</string>",
		"<string>run</string>",
		"<string>Background</string>",
		"/Users/test/Library/Logs/BakGuard/daemon.log",
	} {
		if !strings.Contains(plist, want) {
			t.Fatalf("plist missing expected %q:\n%s", want, plist)
		}
	}
}
