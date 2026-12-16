package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/cli"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	cp := make([]byte, b.buf.Len())
	copy(cp, b.buf.Bytes())
	return cp
}

func (b *syncBuffer) String() string {
	return string(b.Bytes())
}

func TestUICommandRejectsAgentMode(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("BAKGUARD_CONFIG", filepath.Join(tmp, "config.yaml"))
	t.Setenv("BAKGUARD_DATA_DIR", filepath.Join(tmp, "data"))

	var out, errBuf bytes.Buffer
	code := cli.ExecuteArgs([]string{"ui", "--actor", "agent:antigravity", "--no-open"}, nil, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit for ui in agent mode")
	}
	if !strings.Contains(errBuf.String(), "agent mode") {
		t.Fatalf("expected agent mode error, got: %s", errBuf.String())
	}
}

func TestUICommandRejectsNonLoopbackListen(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("BAKGUARD_CONFIG", filepath.Join(tmp, "config.yaml"))
	t.Setenv("BAKGUARD_DATA_DIR", filepath.Join(tmp, "data"))

	var initOut, initErr bytes.Buffer
	if code := cli.ExecuteArgs([]string{"init", "--json"}, nil, &initOut, &initErr); code != 0 {
		t.Fatalf("init failed (%d): %s", code, initErr.String())
	}

	var out, errBuf bytes.Buffer
	code := cli.ExecuteArgs([]string{"ui", "--listen", "0.0.0.0:8787", "--no-open"}, nil, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit for non-loopback --listen")
	}
	if !strings.Contains(errBuf.String(), "loopback") {
		t.Fatalf("expected loopback error, got: %s", errBuf.String())
	}
}

func TestUICommandServesLoopbackAndShutsDownOnCancel(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("BAKGUARD_CONFIG", filepath.Join(tmp, "config.yaml"))
	t.Setenv("BAKGUARD_DATA_DIR", filepath.Join(tmp, "data"))

	var initOut, initErr bytes.Buffer
	if code := cli.ExecuteArgs([]string{"init", "--json"}, nil, &initOut, &initErr); code != 0 {
		t.Fatalf("init failed (%d): %s", code, initErr.String())
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var out, errBuf syncBuffer
	root := cli.NewRootCmd()
	root.SetArgs([]string{"ui", "--listen", "127.0.0.1:0", "--no-open", "--json"})
	root.SetOut(&out)
	root.SetErr(&errBuf)

	done := make(chan error, 1)
	go func() {
		done <- root.ExecuteContext(ctx)
	}()

	var payload struct {
		ListenAddr string `json:"listen_addr"`
		URL        string `json:"url"`
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b := bytes.TrimSpace(out.Bytes()); len(b) > 0 {
			if err := json.Unmarshal(b, &payload); err == nil && payload.URL != "" {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if payload.URL == "" {
		cancel()
		t.Fatalf("timed out waiting for bakguard ui startup; stderr=%s", errBuf.String())
	}

	parts := strings.SplitN(payload.URL, "#token=", 2)
	if len(parts) != 2 {
		cancel()
		t.Fatalf("unexpected launch URL %q", payload.URL)
	}
	baseURL := strings.TrimSuffix(parts[0], "/")
	tok := parts[1]

	req, err := http.NewRequest(http.MethodGet, baseURL+"/api/local/overview", nil)
	if err != nil {
		cancel()
		t.Fatalf("new req: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("GET overview: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("GET overview = %d, want 200", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ui command returned error on cancel: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for ui command shutdown")
	}
}
