package local_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/local"
	"github.com/edynasty/bakguard/internal/store/storetest"
)

func TestLocalStoreContract(t *testing.T) {
	root := filepath.Join(t.TempDir(), "vault")
	s, err := local.New("local-vault", "local", root)
	if err != nil {
		t.Fatalf("local.New() error = %v", err)
	}
	if _, ok := any(s).(store.AtomicLocker); !ok {
		t.Fatal("local.Store must implement store.AtomicLocker")
	}
	storetest.RunContract(t, s)

	// Verify Delete on missing key returns ErrNotFound explicitly on local store.
	if err := s.Delete(context.Background(), "missing/key"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Delete(missing) error = %v, want ErrNotFound", err)
	}

	// Verify 0600 permissions on stored objects.
	key := "repo.json"
	if err := s.Put(context.Background(), key, strings.NewReader("{}"), 2); err != nil {
		t.Fatalf("Put(repo.json) error = %v", err)
	}
	info, err := os.Stat(filepath.Join(root, key))
	if err != nil {
		t.Fatalf("os.Stat() error = %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("file mode = %04o, want 0600", mode)
	}
}

func TestMountStoreContract(t *testing.T) {
	mountRoot := t.TempDir()
	s, err := local.New("usb-mount", "mount", mountRoot)
	if err != nil {
		t.Fatalf("local.New(mount) error = %v", err)
	}
	if s.Type() != "mount" {
		t.Fatalf("Type() = %q, want %q", s.Type(), "mount")
	}
	storetest.RunContract(t, s)

	// Unmounted path should fail Ping without creating the missing mountpoint.
	missing := filepath.Join(t.TempDir(), "unmounted")
	unmounted, err := local.New("offline-mount", "mount", missing)
	if err != nil {
		t.Fatalf("local.New(unmounted) error = %v", err)
	}
	if err := unmounted.Ping(context.Background()); err == nil {
		t.Fatal("Ping() on missing mountpoint must fail")
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mount store must not create missing mountpoint, stat err = %v", err)
	}
}
