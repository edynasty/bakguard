package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

var (
	// ErrNotFound indicates the requested object does not exist in the store.
	ErrNotFound = errors.New("store: object not found")
	// ErrAlreadyExists indicates an object already exists when exclusive creation was requested.
	ErrAlreadyExists = errors.New("store: object already exists")
	// ErrInvalidKey indicates a malformed or unsafe object key.
	ErrInvalidKey = errors.New("store: invalid key")
)

// ObjectInfo describes metadata for a stored object.
type ObjectInfo struct {
	Key     string
	Size    int64
	ModTime time.Time
	ETag    string
}

// Store defines the unified object storage backend interface.
type Store interface {
	Name() string
	Type() string
	Put(ctx context.Context, key string, r io.Reader, size int64) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Stat(ctx context.Context, key string) (ObjectInfo, error)
	List(ctx context.Context, prefix string) ([]ObjectInfo, error)
	Delete(ctx context.Context, key string) error
	Ping(ctx context.Context) error
}

// AtomicLocker is an optional interface implemented by backends that support
// atomic create-if-absent semantics for lock coordination.
type AtomicLocker interface {
	PutIfAbsent(ctx context.Context, key string, r io.Reader, size int64) error
}

// ValidateKey checks that key is a safe, normalized, slash-separated relative path.
func ValidateKey(key string) error {
	if key == "" {
		return fmt.Errorf("%w: empty key", ErrInvalidKey)
	}
	if strings.ContainsRune(key, '\x00') {
		return fmt.Errorf("%w: NUL byte in key %q", ErrInvalidKey, key)
	}
	if strings.ContainsRune(key, '\\') {
		return fmt.Errorf("%w: backslash in key %q", ErrInvalidKey, key)
	}
	if strings.HasPrefix(key, "/") || strings.HasSuffix(key, "/") {
		return fmt.Errorf("%w: leading or trailing slash in key %q", ErrInvalidKey, key)
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%w: invalid path segment %q in key %q", ErrInvalidKey, seg, key)
		}
	}
	return nil
}

// ValidatePrefix validates a List prefix, permitting "" or a trailing slash
// while rejecting path traversal, backslashes, NUL bytes, and leading slashes.
func ValidatePrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	if strings.HasPrefix(prefix, "/") {
		return fmt.Errorf("%w: leading slash in prefix %q", ErrInvalidKey, prefix)
	}
	trimmed := strings.TrimSuffix(prefix, "/")
	if trimmed == "" {
		return fmt.Errorf("%w: invalid prefix %q", ErrInvalidKey, prefix)
	}
	return ValidateKey(trimmed)
}

// IsSyncDirType reports whether storeType is an eventually-consistent desktop
// sync directory backend.
func IsSyncDirType(storeType string) bool {
	switch storeType {
	case "icloud", "gdrive-sync", "onedrive-sync":
		return true
	default:
		return false
	}
}
