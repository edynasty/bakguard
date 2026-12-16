package rclonestore_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/store"
	rclonestore "github.com/edynasty/bakguard/internal/store/rclone"
	"github.com/edynasty/bakguard/internal/store/storetest"
)

type fakeObj struct {
	data    []byte
	modTime time.Time
}

type fakeRcloneRunner struct {
	mu      sync.Mutex
	remotes map[string]bool
	objects map[string]fakeObj
	calls   [][]string
}

func newFakeRcloneRunner(remotes ...string) *fakeRcloneRunner {
	r := &fakeRcloneRunner{
		remotes: make(map[string]bool),
		objects: make(map[string]fakeObj),
	}
	for _, rem := range remotes {
		r.remotes[rem] = true
	}
	return r
}

func (f *fakeRcloneRunner) splitTarget(target string) (string, string, error) {
	idx := strings.IndexByte(target, ':')
	if idx <= 0 {
		return "", "", fmt.Errorf("invalid remote target %q", target)
	}
	remote := target[:idx]
	if !f.remotes[remote] {
		return "", "", fmt.Errorf("didn't find section in config file (%s)", remote)
	}
	p := strings.Trim(target[idx+1:], "/")
	return remote, p, nil
}

func (f *fakeRcloneRunner) Run(ctx context.Context, _ string, args []string, stdin io.Reader) ([]byte, []byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	f.mu.Lock()
	f.calls = append(f.calls, append([]string(nil), args...))
	f.mu.Unlock()

	if len(args) == 0 {
		return nil, []byte("missing command"), errors.New("exit status 1")
	}

	switch args[0] {
	case "rcat":
		if len(args) != 2 {
			return nil, []byte("usage: rcat <dst>"), errors.New("exit status 1")
		}
		var data []byte
		if stdin != nil {
			var err error
			data, err = io.ReadAll(stdin)
			if err != nil {
				return nil, []byte(err.Error()), errors.New("exit status 1")
			}
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		rem, p, err := f.splitTarget(args[1])
		if err != nil {
			return nil, []byte(err.Error()), errors.New("exit status 1")
		}
		if p == "" {
			return nil, []byte("empty key"), errors.New("exit status 1")
		}
		f.objects[rem+":"+p] = fakeObj{
			data:    data,
			modTime: time.Now().UTC().Truncate(time.Second),
		}
		return nil, nil, nil

	case "lsjson":
		isStat := false
		recursive := false
		filesOnly := false
		var target string
		for _, a := range args[1:] {
			switch a {
			case "--stat":
				isStat = true
			case "-R":
				recursive = true
			case "--files-only":
				filesOnly = true
			default:
				target = a
			}
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		rem, p, err := f.splitTarget(target)
		if err != nil {
			return nil, []byte(err.Error()), errors.New("exit status 1")
		}
		type item struct {
			Path    string `json:"Path"`
			Name    string `json:"Name"`
			Size    int64  `json:"Size"`
			ModTime string `json:"ModTime"`
			IsDir   bool   `json:"IsDir"`
		}
		if isStat {
			obj, ok := f.objects[rem+":"+p]
			if !ok {
				return nil, []byte("object not found"), errors.New("exit status 3")
			}
			b, _ := json.Marshal(item{
				Path:    path.Base(p),
				Name:    path.Base(p),
				Size:    int64(len(obj.data)),
				ModTime: obj.modTime.Format(time.RFC3339),
				IsDir:   false,
			})
			return b, nil, nil
		}
		if !recursive || !filesOnly {
			return nil, []byte("expected -R --files-only"), errors.New("exit status 1")
		}
		prefix := rem + ":"
		if p != "" {
			prefix += p + "/"
		}
		var keys []string
		for k := range f.objects {
			if strings.HasPrefix(k, prefix) {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		if p != "" && len(keys) == 0 {
			return nil, []byte("directory not found"), errors.New("exit status 3")
		}
		items := make([]item, 0, len(keys))
		for _, k := range keys {
			rel := strings.TrimPrefix(k, prefix)
			obj := f.objects[k]
			items = append(items, item{
				Path:    rel,
				Name:    path.Base(rel),
				Size:    int64(len(obj.data)),
				ModTime: obj.modTime.Format(time.RFC3339),
				IsDir:   false,
			})
		}
		b, _ := json.Marshal(items)
		return b, nil, nil

	case "deletefile":
		if len(args) != 2 {
			return nil, []byte("usage: deletefile <dst>"), errors.New("exit status 1")
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		rem, p, err := f.splitTarget(args[1])
		if err != nil {
			return nil, []byte(err.Error()), errors.New("exit status 1")
		}
		full := rem + ":" + p
		if _, ok := f.objects[full]; !ok {
			return nil, []byte("object not found"), errors.New("exit status 3")
		}
		delete(f.objects, full)
		return nil, nil, nil

	case "lsf":
		target := args[len(args)-1]
		f.mu.Lock()
		defer f.mu.Unlock()
		rem, p, err := f.splitTarget(target)
		if err != nil {
			return nil, []byte(err.Error()), errors.New("exit status 1")
		}
		if p != "" {
			prefix := rem + ":" + p + "/"
			found := false
			for k := range f.objects {
				if strings.HasPrefix(k, prefix) {
					found = true
					break
				}
			}
			if !found {
				return nil, []byte("directory not found"), errors.New("exit status 3")
			}
		}
		return nil, nil, nil

	default:
		return nil, []byte("unsupported command"), errors.New("exit status 1")
	}
}

func (f *fakeRcloneRunner) OpenStdout(ctx context.Context, _ string, args []string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.calls = append(f.calls, append([]string(nil), args...))
	f.mu.Unlock()

	if len(args) != 2 || args[0] != "cat" {
		return nil, errors.New("expected cat <target>")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	rem, p, err := f.splitTarget(args[1])
	if err != nil {
		return nil, err
	}
	obj, ok := f.objects[rem+":"+p]
	if !ok {
		return nil, errors.New("object not found")
	}
	return io.NopCloser(bytes.NewReader(append([]byte(nil), obj.data...))), nil
}

func TestRcloneStoreContract(t *testing.T) {
	runner := newFakeRcloneRunner("dropbox")
	s, err := rclonestore.New(rclonestore.Config{
		Name:   "dropbox-rclone",
		Remote: "dropbox",
		Prefix: "bakguard/vault",
		Runner: runner,
	})
	if err != nil {
		t.Fatalf("rclonestore.New() error = %v", err)
	}
	if s.Type() != "rclone" {
		t.Fatalf("Type() = %q, want %q", s.Type(), "rclone")
	}
	if _, ok := any(s).(store.AtomicLocker); ok {
		t.Fatal("rclonestore.Store must not implement store.AtomicLocker")
	}

	storetest.RunContract(t, s)
}

func TestRcloneValidationAndTargetFormatting(t *testing.T) {
	runner := newFakeRcloneRunner("mega")
	s, err := rclonestore.New(rclonestore.Config{
		Name:   "mega-rclone",
		Remote: "mega:",
		Prefix: "/backups/app/",
		Runner: runner,
	})
	if err != nil {
		t.Fatalf("rclonestore.New() error = %v", err)
	}

	ctx := context.Background()
	for _, bad := range []string{"", "../secret", "/abs", "a//b", "a/./b", `a\b`} {
		if err := s.Put(ctx, bad, bytes.NewReader([]byte("x")), 1); !errors.Is(err, store.ErrInvalidKey) {
			t.Fatalf("Put(%q) = %v, want ErrInvalidKey", bad, err)
		}
		if _, err := s.Get(ctx, bad); !errors.Is(err, store.ErrInvalidKey) {
			t.Fatalf("Get(%q) = %v, want ErrInvalidKey", bad, err)
		}
		if _, err := s.Stat(ctx, bad); !errors.Is(err, store.ErrInvalidKey) {
			t.Fatalf("Stat(%q) = %v, want ErrInvalidKey", bad, err)
		}
		if err := s.Delete(ctx, bad); !errors.Is(err, store.ErrInvalidKey) {
			t.Fatalf("Delete(%q) = %v, want ErrInvalidKey", bad, err)
		}
	}
	if _, err := s.List(ctx, "../bad/"); !errors.Is(err, store.ErrInvalidKey) {
		t.Fatalf("List(../bad/) = %v, want ErrInvalidKey", err)
	}

	runner.mu.Lock()
	callsBefore := len(runner.calls)
	runner.mu.Unlock()
	if callsBefore != 0 {
		t.Fatalf("invalid keys triggered %d subprocess calls, want 0", callsBefore)
	}

	if err := s.Put(ctx, "repo.json", bytes.NewReader([]byte("{}")), 2); err != nil {
		t.Fatalf("Put(repo.json) error = %v", err)
	}
	runner.mu.Lock()
	firstCall := runner.calls[0]
	runner.mu.Unlock()
	if len(firstCall) != 2 || firstCall[0] != "rcat" || firstCall[1] != "mega:backups/app/repo.json" {
		t.Fatalf("first rclone call = %v, want [rcat mega:backups/app/repo.json]", firstCall)
	}
}

func TestRcloneOSExecRunner(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable(): %v", err)
	}
	t.Setenv("GO_WANT_HELPER_PROCESS", "1")

	s, err := rclonestore.New(rclonestore.Config{
		Name:   "exec-rclone",
		Remote: "helper",
		Binary: exe,
	})
	if err != nil {
		t.Fatalf("rclonestore.New() error = %v", err)
	}

	ctx := context.Background()
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("Ping() via osExecRunner error = %v", err)
	}
	if err := s.Put(ctx, "hello.txt", bytes.NewReader([]byte("world")), 5); err != nil {
		t.Fatalf("Put() via osExecRunner error = %v", err)
	}
	rc, err := s.Get(ctx, "hello.txt")
	if err != nil {
		t.Fatalf("Get() via osExecRunner error = %v", err)
	}
	got, err := io.ReadAll(rc)
	closeErr := rc.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("Get() read=%v close=%v", err, closeErr)
	}
	if string(got) != "streamed-payload" {
		t.Fatalf("Get() = %q, want %q", got, "streamed-payload")
	}

	if _, err := s.Stat(ctx, "missing.txt"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Stat(missing) via osExecRunner = %v, want ErrNotFound", err)
	}
}

func TestMain(m *testing.M) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") == "1" {
		os.Exit(runHelperProcess(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func runHelperProcess(args []string) int {
	if len(args) == 0 {
		return 1
	}
	switch args[0] {
	case "lsf":
		return 0
	case "rcat":
		_, _ = io.ReadAll(os.Stdin)
		return 0
	case "lsjson":
		target := args[len(args)-1]
		if strings.HasSuffix(target, "missing.txt") {
			_, _ = fmt.Fprintln(os.Stderr, "object not found")
			return 3
		}
		_, _ = fmt.Fprintln(os.Stdout, `{"Path":"hello.txt","Name":"hello.txt","Size":16,"ModTime":"2026-12-16T00:00:00Z","IsDir":false}`)
		return 0
	case "cat":
		_, _ = fmt.Fprint(os.Stdout, "streamed-payload")
		return 0
	default:
		return 1
	}
}
