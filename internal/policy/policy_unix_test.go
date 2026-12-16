//go:build !windows

package policy_test

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/policy"
)

func runWithTimeout[T any](t *testing.T, label string, fn func() (T, error)) T {
	t.Helper()
	type result struct {
		val T
		err error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := fn()
		ch <- result{val: v, err: err}
	}()
	select {
	case res := <-ch:
		if res.err != nil {
			t.Fatalf("%s failed: %v", label, res.err)
		}
		return res.val
	case <-time.After(2 * time.Second):
		t.Fatalf("%s hung for >2s", label)
		var zero T
		return zero
	}
}

func TestPolicySkipsFIFOAndUnixSocketWithoutHangOrError(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available")
	}

	// Keep base path short for macOS sun_path <= 104 bytes limit on Unix sockets.
	shortBase, err := os.MkdirTemp("", "bgpol-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shortBase) })

	repoDir := filepath.Join(shortBase, "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatalf("MkdirAll repo: %v", err)
	}
	runGit(t, repoDir, "init")
	runGit(t, repoDir, "config", "user.email", "test@example.com")
	runGit(t, repoDir, "config", "user.name", "BakGuard Test")

	appFile := filepath.Join(repoDir, "app.go")
	writeTestFile(t, appFile, []byte("package main\nfunc main() {}\n"))
	runGit(t, repoDir, "add", "app.go")
	runGit(t, repoDir, "commit", "-m", "init")

	cleanOnlyHash := runWithTimeout(t, "ComputeContentHash(cleanOnly)", func() (string, error) {
		return policy.ComputeContentHash(repoDir, nil)
	})

	// Create a real Unix domain socket and a real FIFO inside the checked directory.
	sockPath := filepath.Join(repoDir, "app.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("net.Listen(unix, %q): %v", sockPath, err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	fifoPath := filepath.Join(repoDir, "events.fifo")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("syscall.Mkfifo(%q): %v", fifoPath, err)
	}

	dirHash := runWithTimeout(t, "ComputeContentHash(dir with socket+fifo)", func() (string, error) {
		return policy.ComputeContentHash(repoDir, nil)
	})
	if dirHash != cleanOnlyHash {
		t.Fatalf("dirHash with socket+fifo = %q, want %q (must skip non-regular entries like snapshot.Save)", dirHash, cleanOnlyHash)
	}

	dirCheck := runWithTimeout(t, "Check(dir with socket+fifo)", func() (*policy.CheckResult, error) {
		return policy.Check(repoDir, nil, time.Now().UTC())
	})
	if dirCheck.Verdict != policy.VerdictSkip || len(dirCheck.Files) != 1 || dirCheck.Files[0].RelPath != "app.go" {
		t.Fatalf("Check(dir) = %+v, want SKIP with only app.go", dirCheck)
	}

	// Direct single-target checks on FIFO and Unix socket must complete promptly without error.
	for _, tc := range []struct {
		name string
		path string
	}{
		{name: "fifo", path: fifoPath},
		{name: "socket", path: sockPath},
	} {
		h := runWithTimeout(t, "ComputeContentHash("+tc.name+")", func() (string, error) {
			return policy.ComputeContentHash(tc.path, nil)
		})
		if !strings.HasPrefix(h, "sha256:") || len(h) != len("sha256:")+64 {
			t.Fatalf("ComputeContentHash(%s) = %q, want sha256:<64 hex>", tc.name, h)
		}
		res := runWithTimeout(t, "Check("+tc.name+")", func() (*policy.CheckResult, error) {
			return policy.Check(tc.path, nil, time.Now().UTC())
		})
		if res.Verdict != policy.VerdictSkip || res.ExitCode != 0 {
			t.Fatalf("Check(%s) = (%s, %d), want SKIP/0", tc.name, res.Verdict, res.ExitCode)
		}
	}
}
