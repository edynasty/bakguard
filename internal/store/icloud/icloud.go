package icloud

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/local"
)

const (
	defaultCloudDocsRel  = "Library/Mobile Documents/com~apple~CloudDocs"
	defaultFolderName    = "BakGuard"
	defaultHydrateTimout = 30 * time.Second
	defaultPollInterval  = 100 * time.Millisecond
)

// Option configures an iCloud Store.
type Option func(*Store)

// WithHydrator overrides the stub hydration function (defaults to `brctl download`).
func WithHydrator(fn func(ctx context.Context, stubPath string) error) Option {
	return func(s *Store) {
		if fn != nil {
			s.hydrator = fn
		}
	}
}

// WithHydrateTimeout sets the maximum duration to wait for an evicted stub to materialize.
func WithHydrateTimeout(d time.Duration) Option {
	return func(s *Store) {
		if d > 0 {
			s.hydrateTimeout = d
		}
	}
}

// WithPollInterval sets the polling interval while waiting for stub materialization.
func WithPollInterval(d time.Duration) Option {
	return func(s *Store) {
		if d > 0 {
			s.pollInterval = d
		}
	}
}

// Store implements store.Store over a macOS iCloud Drive directory.
// It deliberately does NOT implement store.AtomicLocker because desktop sync
// folders are eventually consistent.
type Store struct {
	inner          *local.Store
	hydrator       func(ctx context.Context, stubPath string) error
	hydrateTimeout time.Duration
	pollInterval   time.Duration
}

// DiscoverRoot locates the macOS iCloud Drive CloudDocs BakGuard folder under home.
func DiscoverRoot(home string) (string, error) {
	if strings.TrimSpace(home) == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("icloud discover: resolve home: %w", err)
		}
	}
	cloudDocs := filepath.Join(home, filepath.FromSlash(defaultCloudDocsRel))
	info, err := os.Stat(cloudDocs)
	if err != nil {
		return "", fmt.Errorf("icloud discover: CloudDocs directory %q not found: %w", cloudDocs, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("icloud discover: %q is not a directory", cloudDocs)
	}
	return filepath.Join(cloudDocs, defaultFolderName), nil
}

// New constructs an iCloud Drive Store rooted at root.
func New(name, root string, opts ...Option) (*Store, error) {
	inner, err := local.New(name, "local", root)
	if err != nil {
		return nil, fmt.Errorf("icloud store: %w", err)
	}
	s := &Store{
		inner:          inner,
		hydrator:       defaultHydrator,
		hydrateTimeout: defaultHydrateTimout,
		pollInterval:   defaultPollInterval,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s, nil
}

// Name returns the configured store name.
func (s *Store) Name() string {
	return s.inner.Name()
}

// Type returns "icloud".
func (s *Store) Type() string {
	return "icloud"
}

// Put writes r to key in the iCloud Drive directory.
func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	return s.inner.Put(ctx, key, r, size)
}

// Get opens key for reading, hydrating an evicted .<name>.icloud stub if present.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidateKey(key); err != nil {
		return nil, err
	}
	if err := s.ensureMaterialized(ctx, key); err != nil {
		return nil, err
	}
	return s.inner.Get(ctx, key)
}

// Stat returns metadata for key, hydrating an evicted .<name>.icloud stub if present.
func (s *Store) Stat(ctx context.Context, key string) (store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return store.ObjectInfo{}, err
	}
	if err := store.ValidateKey(key); err != nil {
		return store.ObjectInfo{}, err
	}
	if err := s.ensureMaterialized(ctx, key); err != nil {
		return store.ObjectInfo{}, err
	}
	return s.inner.Stat(ctx, key)
}

// List returns all objects matching prefix, normalizing evicted .<name>.icloud
// placeholder entries to their logical object keys.
func (s *Store) List(ctx context.Context, prefix string) ([]store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidatePrefix(prefix); err != nil {
		return nil, err
	}

	root := s.inner.Root()
	seen := make(map[string]store.ObjectInfo)

	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}

		relSlash := filepath.ToSlash(rel)
		if d.IsDir() {
			if !local.DirMayMatchPrefix(relSlash, prefix) {
				return filepath.SkipDir
			}
			return nil
		}

		if local.IsTempName(d.Name()) {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return err
		}

		if realName, isStub := parseStubName(d.Name()); isStub {
			realKey := path.Join(path.Dir(relSlash), realName)
			if prefix != "" && !strings.HasPrefix(realKey, prefix) {
				return nil
			}
			if _, exists := seen[realKey]; !exists {
				seen[realKey] = store.ObjectInfo{
					Key:     realKey,
					Size:    info.Size(),
					ModTime: info.ModTime(),
				}
			}
			return nil
		}

		if prefix != "" && !strings.HasPrefix(relSlash, prefix) {
			return nil
		}
		seen[relSlash] = store.ObjectInfo{
			Key:     relSlash,
			Size:    info.Size(),
			ModTime: info.ModTime(),
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("icloud store: list %q: %w", prefix, err)
	}

	out := make([]store.ObjectInfo, 0, len(seen))
	for _, obj := range seen {
		out = append(out, obj)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Key < out[j].Key
	})
	return out, nil
}

// Delete removes key (or its evicted .<name>.icloud placeholder if evicted).
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := store.ValidateKey(key); err != nil {
		return err
	}

	stub := stubPathFor(filepath.Join(s.inner.Root(), filepath.FromSlash(key)))
	err := s.inner.Delete(ctx, key)
	if err == nil {
		_ = os.Remove(stub)
		return nil
	}
	if errors.Is(err, store.ErrNotFound) {
		if info, statErr := os.Stat(stub); statErr == nil && !info.IsDir() {
			if rmErr := os.Remove(stub); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				return fmt.Errorf("icloud store: delete stub %q: %w", key, rmErr)
			}
			return nil
		}
	}
	return err
}

// Ping verifies the iCloud Drive store root is reachable.
func (s *Store) Ping(ctx context.Context) error {
	return s.inner.Ping(ctx)
}

func (s *Store) ensureMaterialized(ctx context.Context, key string) error {
	fullPath := filepath.Join(s.inner.Root(), filepath.FromSlash(key))
	if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
		return nil
	}

	stub := stubPathFor(fullPath)
	stubInfo, err := os.Stat(stub)
	if err != nil || stubInfo.IsDir() {
		return fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}

	waitCtx := ctx
	var cancel context.CancelFunc
	if s.hydrateTimeout > 0 {
		waitCtx, cancel = context.WithTimeout(ctx, s.hydrateTimeout)
		defer cancel()
	}

	if err := s.hydrator(waitCtx, stub); err != nil {
		return fmt.Errorf("icloud store: hydrate %q: %w", key, err)
	}

	if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
		return nil
	}

	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-waitCtx.Done():
			return fmt.Errorf("icloud store: wait for hydration of %q: %w", key, waitCtx.Err())
		case <-ticker.C:
			if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
				return nil
			}
		}
	}
}

func defaultHydrator(ctx context.Context, stubPath string) error {
	cmd := exec.CommandContext(ctx, "brctl", "download", stubPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("brctl download %q: %w (%s)", stubPath, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func stubPathFor(fullPath string) string {
	return filepath.Join(filepath.Dir(fullPath), "."+filepath.Base(fullPath)+".icloud")
}

func parseStubName(name string) (string, bool) {
	const suffix = ".icloud"
	if !strings.HasPrefix(name, ".") || !strings.HasSuffix(name, suffix) {
		return "", false
	}
	if len(name) <= 1+len(suffix) {
		return "", false
	}
	realName := name[1 : len(name)-len(suffix)]
	if realName == "" || realName == "." || realName == ".." {
		return "", false
	}
	return realName, true
}
