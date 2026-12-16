package icloud_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/icloud"
	"github.com/edynasty/bakguard/internal/store/storetest"
)

func TestICloudStoreContract(t *testing.T) {
	root := filepath.Join(t.TempDir(), "BakGuard")
	s, err := icloud.New("icloud-main", root)
	if err != nil {
		t.Fatalf("icloud.New() error = %v", err)
	}
	if s.Type() != "icloud" {
		t.Fatalf("Type() = %q, want %q", s.Type(), "icloud")
	}
	if !store.IsSyncDirType(s.Type()) {
		t.Fatalf("IsSyncDirType(%q) = false, want true", s.Type())
	}
	storetest.RunContract(t, s)
}

func TestICloudDiscoverRoot(t *testing.T) {
	home := t.TempDir()
	if _, err := icloud.DiscoverRoot(home); err == nil {
		t.Fatal("DiscoverRoot() without CloudDocs dir must fail")
	}

	cloudDocs := filepath.Join(home, "Library", "Mobile Documents", "com~apple~CloudDocs")
	if err := os.MkdirAll(cloudDocs, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	got, err := icloud.DiscoverRoot(home)
	if err != nil {
		t.Fatalf("DiscoverRoot() error = %v", err)
	}
	want := filepath.Join(cloudDocs, "BakGuard")
	if got != want {
		t.Fatalf("DiscoverRoot() = %q, want %q", got, want)
	}
}

func TestICloudStoreHydratesEvictedStub(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "BakGuard")

	t.Run("HydratesStubOnGetAndStatAndListsWithoutSuffix", func(t *testing.T) {
		var calls atomic.Int32
		realData := []byte("hydrated-icloud-blob-bytes")
		realRel := filepath.Join("blobs", "sha256", "aa", "bb", "foo")
		stubRel := filepath.Join("blobs", "sha256", "aa", "bb", ".foo.icloud")

		stubFull := filepath.Join(root, stubRel)
		realFull := filepath.Join(root, realRel)
		if err := os.MkdirAll(filepath.Dir(stubFull), 0o700); err != nil {
			t.Fatalf("MkdirAll() error = %v", err)
		}
		if err := os.WriteFile(stubFull, []byte("bplist-evicted-stub"), 0o600); err != nil {
			t.Fatalf("WriteFile(stub) error = %v", err)
		}

		s, err := icloud.New(
			"icloud-test",
			root,
			icloud.WithHydrator(func(ctx context.Context, stubPath string) error {
				calls.Add(1)
				if stubPath != stubFull {
					return errors.New("unexpected stub path: " + stubPath)
				}
				// Materialize real file atomically via sibling temp file after hydrator starts to exercise polling too.
				go func() {
					time.Sleep(15 * time.Millisecond)
					tmp, tmpErr := os.CreateTemp(filepath.Dir(realFull), ".bakguard-tmp-hydrate-*")
					if tmpErr != nil {
						return
					}
					tmpPath := tmp.Name()
					if _, writeErr := tmp.Write(realData); writeErr != nil {
						_ = tmp.Close()
						_ = os.Remove(tmpPath)
						return
					}
					if closeErr := tmp.Close(); closeErr != nil {
						_ = os.Remove(tmpPath)
						return
					}
					if renameErr := os.Rename(tmpPath, realFull); renameErr != nil {
						_ = os.Remove(tmpPath)
						return
					}
					_ = os.Remove(stubFull)
				}()
				return nil
			}),
			icloud.WithPollInterval(5*time.Millisecond),
			icloud.WithHydrateTimeout(500*time.Millisecond),
		)
		if err != nil {
			t.Fatalf("icloud.New() error = %v", err)
		}

		// List must expose the evicted stub under its normalized real key.
		objs, err := s.List(ctx, "blobs/")
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		var keys []string
		for _, o := range objs {
			keys = append(keys, o.Key)
		}
		wantKeys := []string{"blobs/sha256/aa/bb/foo"}
		if !slices.Equal(keys, wantKeys) {
			t.Fatalf("List() keys = %v, want %v", keys, wantKeys)
		}

		// Get must invoke hydrator and return the real materialized bytes.
		rc, err := s.Get(ctx, "blobs/sha256/aa/bb/foo")
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		got, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("ReadAll() error = %v", err)
		}
		if string(got) != string(realData) {
			t.Fatalf("Get() = %q, want %q", got, realData)
		}
		if calls.Load() != 1 {
			t.Fatalf("hydrator call count = %d, want 1", calls.Load())
		}

		// Subsequent Stat reads the materialized file without re-invoking hydrator.
		info, err := s.Stat(ctx, "blobs/sha256/aa/bb/foo")
		if err != nil {
			t.Fatalf("Stat() error = %v", err)
		}
		if info.Size != int64(len(realData)) {
			t.Fatalf("Stat().Size = %d, want %d", info.Size, len(realData))
		}
		if calls.Load() != 1 {
			t.Fatalf("hydrator call count after Stat = %d, want 1", calls.Load())
		}
	})

	t.Run("TimeoutWhenHydratorNeverMaterializes", func(t *testing.T) {
		rootTimeout := filepath.Join(t.TempDir(), "BakGuard")
		stubFull := filepath.Join(rootTimeout, ".never.icloud")
		if err := os.MkdirAll(rootTimeout, 0o700); err != nil {
			t.Fatalf("MkdirAll() error = %v", err)
		}
		if err := os.WriteFile(stubFull, []byte("bplist-evicted-stub"), 0o600); err != nil {
			t.Fatalf("WriteFile(stub) error = %v", err)
		}

		var calls atomic.Int32
		s, err := icloud.New(
			"icloud-timeout",
			rootTimeout,
			icloud.WithHydrator(func(ctx context.Context, stubPath string) error {
				calls.Add(1)
				return nil // Never materializes the real file
			}),
			icloud.WithPollInterval(5*time.Millisecond),
			icloud.WithHydrateTimeout(40*time.Millisecond),
		)
		if err != nil {
			t.Fatalf("icloud.New() error = %v", err)
		}

		_, err = s.Get(ctx, "never")
		if err == nil {
			t.Fatal("Get() must fail with timeout error when stub never materializes")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Get() error = %v, want context.DeadlineExceeded", err)
		}
		if calls.Load() != 1 {
			t.Fatalf("hydrator call count = %d, want 1", calls.Load())
		}

		if _, err := s.Stat(ctx, "never"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Stat() error = %v, want context.DeadlineExceeded", err)
		}
	})
}
