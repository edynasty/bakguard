package gdrive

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
	storeType         = "gdrive-sync"
	defaultFolderName = "BakGuard"
)

// SyncStore implements store.Store over a Google Drive Desktop Sync folder.
// It deliberately does NOT implement store.AtomicLocker.
type SyncStore struct {
	inner *local.Store
}

// DiscoverSyncRoot locates a Google Drive Desktop Sync root under home, checking
// ~/Library/CloudStorage/GoogleDrive-* (preferring a "My Drive" subdir if present)
// and falling back to ~/Google Drive.
func DiscoverSyncRoot(home string) (string, error) {
	if strings.TrimSpace(home) == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("gdrive-sync discover: resolve home: %w", err)
		}
	}

	cloudStorage := filepath.Join(home, "Library", "CloudStorage")
	if base := local.FindFirstDirWithPrefix(cloudStorage, "GoogleDrive-"); base != "" {
		myDrive := filepath.Join(base, "My Drive")
		if info, statErr := os.Stat(myDrive); statErr == nil && info.IsDir() {
			return filepath.Join(myDrive, defaultFolderName), nil
		}
		return filepath.Join(base, defaultFolderName), nil
	}

	fallback := filepath.Join(home, "Google Drive")
	if info, err := os.Stat(fallback); err == nil && info.IsDir() {
		myDrive := filepath.Join(fallback, "My Drive")
		if myInfo, statErr := os.Stat(myDrive); statErr == nil && myInfo.IsDir() {
			return filepath.Join(myDrive, defaultFolderName), nil
		}
		return filepath.Join(fallback, defaultFolderName), nil
	}

	return "", fmt.Errorf("gdrive-sync discover: no Google Drive sync directory found under %q", home)
}

// NewSyncStore constructs a Google Drive Desktop Sync Store rooted at root.
func NewSyncStore(name, root string) (*SyncStore, error) {
	inner, err := local.New(name, "local", root)
	if err != nil {
		return nil, fmt.Errorf("gdrive-sync store: %w", err)
	}
	return &SyncStore{inner: inner}, nil
}

// Name returns the configured store name.
func (s *SyncStore) Name() string {
	return s.inner.Name()
}

// Type returns "gdrive-sync".
func (s *SyncStore) Type() string {
	return storeType
}

// Put writes r to key in the Google Drive sync directory.
func (s *SyncStore) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	return s.inner.Put(ctx, key, r, size)
}

// Get opens key for reading from the Google Drive sync directory.
func (s *SyncStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	return s.inner.Get(ctx, key)
}

// Stat returns metadata for key in the Google Drive sync directory.
func (s *SyncStore) Stat(ctx context.Context, key string) (store.ObjectInfo, error) {
	return s.inner.Stat(ctx, key)
}

// List returns all objects matching prefix sorted by Key.
func (s *SyncStore) List(ctx context.Context, prefix string) ([]store.ObjectInfo, error) {
	return s.inner.List(ctx, prefix)
}

// Delete removes key from the Google Drive sync directory.
func (s *SyncStore) Delete(ctx context.Context, key string) error {
	return s.inner.Delete(ctx, key)
}

// Ping verifies the Google Drive sync directory is reachable.
func (s *SyncStore) Ping(ctx context.Context) error {
	return s.inner.Ping(ctx)
}
