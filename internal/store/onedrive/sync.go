package onedrive

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/local"
)

const (
	storeType         = "onedrive-sync"
	defaultFolderName = "BakGuard"
)

// SyncStore implements store.Store over a OneDrive Desktop Sync folder.
// It deliberately does NOT implement store.AtomicLocker.
type SyncStore struct {
	inner *local.Store
}

// DiscoverSyncRoot locates a OneDrive Desktop Sync root under home, checking
// ~/Library/CloudStorage/OneDrive-* and falling back to ~/OneDrive*.
func DiscoverSyncRoot(home string) (string, error) {
	if strings.TrimSpace(home) == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("onedrive-sync discover: resolve home: %w", err)
		}
	}

	cloudStorage := filepath.Join(home, "Library", "CloudStorage")
	if match := local.FindFirstDirWithPrefix(cloudStorage, "OneDrive-"); match != "" {
		return filepath.Join(match, defaultFolderName), nil
	}

	if match := local.FindFirstDirWithPrefix(home, "OneDrive"); match != "" {
		return filepath.Join(match, defaultFolderName), nil
	}

	return "", fmt.Errorf("onedrive-sync discover: no OneDrive sync directory found under %q", home)
}

// NewSyncStore constructs a OneDrive Desktop Sync Store rooted at root.
func NewSyncStore(name, root string) (*SyncStore, error) {
	inner, err := local.New(name, "local", root)
	if err != nil {
		return nil, fmt.Errorf("onedrive-sync store: %w", err)
	}
	return &SyncStore{inner: inner}, nil
}

// Name returns the configured store name.
func (s *SyncStore) Name() string {
	return s.inner.Name()
}

// Type returns "onedrive-sync".
func (s *SyncStore) Type() string {
	return storeType
}

// Put writes r to key in the OneDrive sync directory.
func (s *SyncStore) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	return s.inner.Put(ctx, key, r, size)
}

// Get opens key for reading from the OneDrive sync directory.
func (s *SyncStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	return s.inner.Get(ctx, key)
}

// Stat returns metadata for key in the OneDrive sync directory.
func (s *SyncStore) Stat(ctx context.Context, key string) (store.ObjectInfo, error) {
	return s.inner.Stat(ctx, key)
}

// List returns all objects matching prefix sorted by Key.
func (s *SyncStore) List(ctx context.Context, prefix string) ([]store.ObjectInfo, error) {
	return s.inner.List(ctx, prefix)
}

// Delete removes key from the OneDrive sync directory.
func (s *SyncStore) Delete(ctx context.Context, key string) error {
	return s.inner.Delete(ctx, key)
}

// Ping verifies the OneDrive sync directory is reachable.
func (s *SyncStore) Ping(ctx context.Context) error {
	return s.inner.Ping(ctx)
}
