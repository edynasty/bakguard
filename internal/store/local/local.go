package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/edynasty/bakguard/internal/store"
)

const tempFilePrefix = ".bakguard-tmp-"

// Store implements store.Store and store.AtomicLocker on a local or mounted
// filesystem directory.
type Store struct {
	name      string
	storeType string
	root      string
}

// New constructs a filesystem-backed Store for storeType "local" or "mount".
func New(name, storeType, root string) (*Store, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("local store: name is required")
	}

	storeType = strings.TrimSpace(storeType)
	if storeType == "" {
		storeType = "local"
	}
	if storeType != "local" && storeType != "mount" {
		return nil, fmt.Errorf("local store: unsupported type %q", storeType)
	}

	root = strings.TrimSpace(root)
	if root == "" {
		return nil, fmt.Errorf("local store: root path is required")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("local store: resolve root %q: %w", root, err)
	}

	if storeType == "local" {
		if err := os.MkdirAll(absRoot, 0o700); err != nil {
			return nil, fmt.Errorf("local store: create root %q: %w", absRoot, err)
		}
	}

	return &Store{
		name:      name,
		storeType: storeType,
		root:      absRoot,
	}, nil
}

// Name returns the configured store name.
func (s *Store) Name() string {
	return s.name
}

// Type returns "local" or "mount".
func (s *Store) Type() string {
	return s.storeType
}

// Root returns the resolved absolute root directory of the store.
func (s *Store) Root() string {
	return s.root
}

// Put writes r atomically to key via a temporary file in the target directory
// followed by chmod 0600 and os.Rename.
func (s *Store) Put(ctx context.Context, key string, r io.Reader, _ int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("local store: nil reader for key %q", key)
	}
	fullPath, err := s.resolveKeyPath(key)
	if err != nil {
		return err
	}
	if err := s.ensureParentDir(fullPath); err != nil {
		return err
	}

	dir := filepath.Dir(fullPath)
	tmp, err := os.CreateTemp(dir, tempFilePrefix+"*")
	if err != nil {
		return fmt.Errorf("local store: create temp file for %q: %w", key, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmp, r); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("local store: write %q: %w", key, err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("local store: chmod %q: %w", key, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("local store: close %q: %w", key, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, fullPath); err != nil {
		return fmt.Errorf("local store: rename %q: %w", key, err)
	}
	cleanup = false
	return nil
}

// PutIfAbsent atomically creates key using O_CREATE|O_EXCL, returning
// store.ErrAlreadyExists if the object already exists.
func (s *Store) PutIfAbsent(ctx context.Context, key string, r io.Reader, _ int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("local store: nil reader for key %q", key)
	}
	fullPath, err := s.resolveKeyPath(key)
	if err != nil {
		return err
	}
	if err := s.ensureParentDir(fullPath); err != nil {
		return err
	}

	f, err := os.OpenFile(fullPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%w: %s", store.ErrAlreadyExists, key)
		}
		return fmt.Errorf("local store: exclusive create %q: %w", key, err)
	}

	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(fullPath)
		}
	}()

	if _, err := io.Copy(f, r); err != nil {
		_ = f.Close()
		return fmt.Errorf("local store: write %q: %w", key, err)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("local store: chmod %q: %w", key, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("local store: close %q: %w", key, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// Get opens key for reading, returning store.ErrNotFound if it does not exist.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fullPath, err := s.resolveKeyPath(key)
	if err != nil {
		return nil, err
	}

	f, err := os.Open(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", store.ErrNotFound, key)
		}
		return nil, fmt.Errorf("local store: open %q: %w", key, err)
	}

	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("local store: stat %q: %w", key, err)
	}
	if info.IsDir() {
		_ = f.Close()
		return nil, fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	return f, nil
}

// Stat returns metadata for key, or store.ErrNotFound if it does not exist.
func (s *Store) Stat(ctx context.Context, key string) (store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return store.ObjectInfo{}, err
	}
	fullPath, err := s.resolveKeyPath(key)
	if err != nil {
		return store.ObjectInfo{}, err
	}

	info, err := os.Stat(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return store.ObjectInfo{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
		}
		return store.ObjectInfo{}, fmt.Errorf("local store: stat %q: %w", key, err)
	}
	if info.IsDir() {
		return store.ObjectInfo{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}

	return store.ObjectInfo{
		Key:     key,
		Size:    info.Size(),
		ModTime: info.ModTime(),
	}, nil
}

// List returns all objects whose keys begin with prefix, sorted by Key.
func (s *Store) List(ctx context.Context, prefix string) ([]store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidatePrefix(prefix); err != nil {
		return nil, err
	}

	var out []store.ObjectInfo
	err := filepath.WalkDir(s.root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		rel, err := filepath.Rel(s.root, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}

		relSlash := filepath.ToSlash(rel)
		if d.IsDir() {
			if !DirMayMatchPrefix(relSlash, prefix) {
				return filepath.SkipDir
			}
			return nil
		}

		if IsTempName(d.Name()) {
			return nil
		}
		if prefix != "" && !strings.HasPrefix(relSlash, prefix) {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, store.ObjectInfo{
			Key:     relSlash,
			Size:    info.Size(),
			ModTime: info.ModTime(),
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("local store: list %q: %w", prefix, err)
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].Key < out[j].Key
	})
	return out, nil
}

// Delete removes key, returning store.ErrNotFound if it does not exist.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fullPath, err := s.resolveKeyPath(key)
	if err != nil {
		return err
	}

	info, err := os.Stat(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %s", store.ErrNotFound, key)
		}
		return fmt.Errorf("local store: stat %q: %w", key, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}

	if err := os.Remove(fullPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %s", store.ErrNotFound, key)
		}
		return fmt.Errorf("local store: delete %q: %w", key, err)
	}
	return nil
}

// Ping verifies that the store root exists and is a readable directory.
func (s *Store) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Stat(s.root)
	if err != nil {
		return fmt.Errorf("local store: ping %q: %w", s.root, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("local store: ping %q: not a directory", s.root)
	}
	f, err := os.Open(s.root)
	if err != nil {
		return fmt.Errorf("local store: ping %q: %w", s.root, err)
	}
	_ = f.Close()
	return nil
}

func (s *Store) resolveKeyPath(key string) (string, error) {
	if err := store.ValidateKey(key); err != nil {
		return "", err
	}
	fullPath := filepath.Join(s.root, filepath.FromSlash(key))
	rel, err := filepath.Rel(s.root, fullPath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: path escapes root: %q", store.ErrInvalidKey, key)
	}
	return fullPath, nil
}

func (s *Store) ensureParentDir(fullPath string) error {
	if s.storeType == "mount" {
		info, err := os.Stat(s.root)
		if err != nil {
			return fmt.Errorf("mount store: root %q unavailable: %w", s.root, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("mount store: root %q is not a directory", s.root)
		}
	}
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o700); err != nil {
		return fmt.Errorf("local store: create parent dir: %w", err)
	}
	return nil
}

// DirMayMatchPrefix reports whether any object inside dirRelSlash could match prefix.
func DirMayMatchPrefix(dirRelSlash, prefix string) bool {
	if prefix == "" {
		return true
	}
	dirPrefix := dirRelSlash + "/"
	return strings.HasPrefix(dirPrefix, prefix) || strings.HasPrefix(prefix, dirPrefix)
}

// IsTempName reports whether name is an internal atomic-write temporary file.
func IsTempName(name string) bool {
	return strings.HasPrefix(name, tempFilePrefix)
}

// FindFirstDirWithPrefix returns the lexicographically first directory inside
// parent whose name starts with prefix, or "" if none exists.
func FindFirstDirWithPrefix(parent, prefix string) string {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return ""
	}
	var matches []string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), prefix) {
			matches = append(matches, filepath.Join(parent, entry.Name()))
		}
	}
	sort.Strings(matches)
	if len(matches) == 0 {
		return ""
	}
	return matches[0]
}
