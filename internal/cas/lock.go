package cas

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/bakguard/internal/store"
)

const (
	gcActiveLockID = "active"
	defaultGCTTL   = 10 * time.Minute
)

var (
	// ErrGCLocked indicates another active GC lock is currently held on the repository.
	ErrGCLocked = errors.New("cas: gc lock is currently held")
	// ErrSyncDirGCBlocked indicates GC was refused on an eventually-consistent desktop
	// sync directory without forceSingleHost.
	ErrSyncDirGCBlocked = errors.New("cas: gc blocked on desktop sync repository without forceSingleHost")
)

// LockLease represents an acquired GC lock lease on a CAS repository.
type LockLease struct {
	repo     *Repo
	key      string
	info     LockInfo
	mu       sync.Mutex
	released bool
}

// Info returns the LockInfo recorded in the acquired lock object.
func (l *LockLease) Info() LockInfo {
	if l == nil {
		return LockInfo{}
	}
	return l.info
}

// Key returns the object key of the acquired lock object.
func (l *LockLease) Key() string {
	if l == nil {
		return ""
	}
	return l.key
}

// Release removes the lock object if it still belongs to this lease.
func (l *LockLease) Release(ctx context.Context) error {
	if l == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released {
		return nil
	}

	existing, err := readLockObject(ctx, l.repo.store, l.key)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			l.released = true
			return nil
		}
		return fmt.Errorf("release gc lock %s: %w", l.key, err)
	}
	if existing.LockID != l.info.LockID {
		l.released = true
		return nil
	}

	if err := l.repo.store.Delete(ctx, l.key); err != nil && !errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("release gc lock %s: %w", l.key, err)
	}
	l.released = true
	return nil
}

// AcquireGCLock acquires an exclusive GC lock on the repository, refusing desktop
// sync backends unless forceSingleHost is true.
func (r *Repo) AcquireGCLock(ctx context.Context, hostID string, ttl time.Duration, forceSingleHost bool) (*LockLease, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if store.IsSyncDirType(r.store.Type()) && !forceSingleHost {
		return nil, fmt.Errorf("%w: store %q (%s) is eventually consistent; pass --force-single-host only when single-host access is guaranteed", ErrSyncDirGCBlocked, r.store.Name(), r.store.Type())
	}

	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return nil, errors.New("acquire gc lock: host_id is required")
	}
	if ttl <= 0 {
		ttl = defaultGCTTL
	}

	activeKey, err := LockKey(gcActiveLockID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	if err := r.reapAndCheckExistingLocks(ctx, now); err != nil {
		return nil, err
	}

	info := LockInfo{
		LockID:    NewULID(),
		HostID:    hostID,
		PID:       os.Getpid(),
		CreatedAt: now,
		ExpiresAt: now.Add(ttl),
	}
	payload, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("acquire gc lock: marshal lock: %w", err)
	}
	payload = append(payload, '\n')

	if locker, ok := r.store.(store.AtomicLocker); ok {
		if err := r.acquireAtomic(ctx, locker, activeKey, payload, now); err != nil {
			return nil, err
		}
	} else {
		if err := r.store.Put(ctx, activeKey, bytes.NewReader(payload), int64(len(payload))); err != nil {
			return nil, fmt.Errorf("acquire gc lock: write %s: %w", activeKey, err)
		}
	}

	return &LockLease{
		repo: r,
		key:  activeKey,
		info: info,
	}, nil
}

func (r *Repo) reapAndCheckExistingLocks(ctx context.Context, now time.Time) error {
	items, err := r.store.List(ctx, "locks/")
	if err != nil {
		return fmt.Errorf("acquire gc lock: list locks: %w", err)
	}
	for _, item := range items {
		if !strings.HasPrefix(item.Key, "locks/gc-") || !strings.HasSuffix(item.Key, ".json") {
			continue
		}
		existing, err := readLockObjectRetry(ctx, r.store, item.Key)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return fmt.Errorf("%w: inspect %s: %v", ErrGCLocked, item.Key, err)
		}
		if now.After(existing.ExpiresAt) {
			if delErr := r.store.Delete(ctx, item.Key); delErr != nil && !errors.Is(delErr, store.ErrNotFound) {
				return fmt.Errorf("acquire gc lock: delete stale lock %s: %w", item.Key, delErr)
			}
			continue
		}
		return fmt.Errorf("%w: held by host %q (lock_id=%s, expires_at=%s)", ErrGCLocked, existing.HostID, existing.LockID, existing.ExpiresAt.Format(time.RFC3339))
	}
	return nil
}

func (r *Repo) acquireAtomic(ctx context.Context, locker store.AtomicLocker, activeKey string, payload []byte, now time.Time) error {
	for attempt := 0; attempt < 2; attempt++ {
		err := locker.PutIfAbsent(ctx, activeKey, bytes.NewReader(payload), int64(len(payload)))
		if err == nil {
			return nil
		}
		if !errors.Is(err, store.ErrAlreadyExists) {
			return fmt.Errorf("acquire gc lock: %w", err)
		}

		existing, readErr := readLockObjectRetry(ctx, r.store, activeKey)
		if readErr != nil {
			if errors.Is(readErr, store.ErrNotFound) && attempt == 0 {
				continue
			}
			return fmt.Errorf("%w: %v", ErrGCLocked, readErr)
		}
		if now.After(existing.ExpiresAt) && attempt == 0 {
			if delErr := r.store.Delete(ctx, activeKey); delErr != nil && !errors.Is(delErr, store.ErrNotFound) {
				return fmt.Errorf("acquire gc lock: delete expired lock: %w", delErr)
			}
			continue
		}
		return fmt.Errorf("%w: held by host %q (lock_id=%s, expires_at=%s)", ErrGCLocked, existing.HostID, existing.LockID, existing.ExpiresAt.Format(time.RFC3339))
	}
	return ErrGCLocked
}

func readLockObjectRetry(ctx context.Context, s store.Store, key string) (LockInfo, error) {
	info, err := readLockObject(ctx, s, key)
	if err == nil || errors.Is(err, store.ErrNotFound) || ctx.Err() != nil {
		return info, err
	}
	// A concurrent PutIfAbsent winner may have created the file before completing its write.
	timer := time.NewTimer(5 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return LockInfo{}, ctx.Err()
	case <-timer.C:
	}
	return readLockObject(ctx, s, key)
}

func readLockObject(ctx context.Context, s store.Store, key string) (LockInfo, error) {
	rc, err := s.Get(ctx, key)
	if err != nil {
		return LockInfo{}, err
	}
	defer func() { _ = rc.Close() }()

	data, err := io.ReadAll(rc)
	if err != nil {
		return LockInfo{}, fmt.Errorf("read %s: %w", key, err)
	}
	var info LockInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return LockInfo{}, fmt.Errorf("parse %s: %w", key, err)
	}
	return info, nil
}
