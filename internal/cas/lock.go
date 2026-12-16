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

	errCorruptLock = errors.New("corrupt lock json")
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

	locker, isAtomic := r.store.(store.AtomicLocker)
	skipKey := ""
	if isAtomic {
		skipKey = activeKey
	}

	now := time.Now().UTC()
	if err := r.reapAndCheckExistingLocks(ctx, now, skipKey); err != nil {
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

	if isAtomic {
		if err := r.acquireAtomic(ctx, locker, activeKey, info, payload, ttl); err != nil {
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

func (r *Repo) reapAndCheckExistingLocks(ctx context.Context, now time.Time, skipKey string) error {
	var (
		items []store.ObjectInfo
		err   error
	)
	for attempt := 0; attempt < 5; attempt++ {
		items, err = r.store.List(ctx, "locks/")
		if err == nil {
			break
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("acquire gc lock: list locks: %w", err)
		}
	}
	if err != nil {
		return fmt.Errorf("acquire gc lock: list locks: %w", err)
	}
	for _, item := range items {
		if item.Key == skipKey {
			continue
		}
		if strings.HasPrefix(item.Key, "locks/reap-") && strings.HasSuffix(item.Key, ".json") {
			existing, err := readLockObjectRetry(ctx, r.store, item.Key)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) || errors.Is(err, errCorruptLock) {
					continue
				}
				return classifyInspectError(ctx, item.Key, err)
			}
			if now.After(existing.ExpiresAt) {
				if delErr := r.store.Delete(ctx, item.Key); delErr != nil && !errors.Is(delErr, store.ErrNotFound) {
					return fmt.Errorf("acquire gc lock: delete stale reaper %s: %w", item.Key, delErr)
				}
			}
			continue
		}
		if !strings.HasPrefix(item.Key, "locks/gc-") || !strings.HasSuffix(item.Key, ".json") {
			continue
		}
		existing, err := readLockObjectRetry(ctx, r.store, item.Key)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return classifyInspectError(ctx, item.Key, err)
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

func (r *Repo) acquireAtomic(ctx context.Context, locker store.AtomicLocker, activeKey string, info LockInfo, payload []byte, ttl time.Duration) error {
	var claimedReapKey string
	defer func() {
		if claimedReapKey != "" && ctx.Err() == nil {
			_ = r.store.Delete(ctx, claimedReapKey)
		}
	}()

	for attempt := 0; attempt < 2; attempt++ {
		err := locker.PutIfAbsent(ctx, activeKey, bytes.NewReader(payload), int64(len(payload)))
		if err == nil {
			return r.verifyLockOwnership(ctx, activeKey, info.LockID)
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if !errors.Is(err, store.ErrAlreadyExists) {
			return fmt.Errorf("acquire gc lock: %w", err)
		}

		existing, readErr := readLockObjectRetry(ctx, r.store, activeKey)
		if readErr != nil {
			if errors.Is(readErr, store.ErrNotFound) && attempt == 0 {
				continue
			}
			return classifyInspectError(ctx, activeKey, readErr)
		}

		now := time.Now().UTC()
		if !now.After(existing.ExpiresAt) || attempt > 0 {
			return fmt.Errorf("%w: held by host %q (lock_id=%s, expires_at=%s)", ErrGCLocked, existing.HostID, existing.LockID, existing.ExpiresAt.Format(time.RFC3339))
		}

		reapKey, err := claimExpiredLockReaper(ctx, locker, existing.LockID, info, now, ttl)
		if err != nil {
			return err
		}
		claimedReapKey = reapKey

		// Re-check expiry and lock identity right before unconditional Delete.
		recheck, recheckErr := readLockObjectRetry(ctx, r.store, activeKey)
		if recheckErr != nil {
			if errors.Is(recheckErr, store.ErrNotFound) {
				continue
			}
			return classifyInspectError(ctx, activeKey, recheckErr)
		}
		if recheck.LockID != existing.LockID || !time.Now().UTC().After(recheck.ExpiresAt) {
			return fmt.Errorf("%w: held by host %q (lock_id=%s, expires_at=%s)", ErrGCLocked, recheck.HostID, recheck.LockID, recheck.ExpiresAt.Format(time.RFC3339))
		}
		if delErr := r.store.Delete(ctx, activeKey); delErr != nil && !errors.Is(delErr, store.ErrNotFound) {
			return fmt.Errorf("acquire gc lock: delete expired lock: %w", delErr)
		}
	}
	return ErrGCLocked
}

func (r *Repo) verifyLockOwnership(ctx context.Context, activeKey, lockID string) error {
	stored, err := readLockObjectRetry(ctx, r.store, activeKey)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: lock %s disappeared after acquisition", ErrGCLocked, activeKey)
		}
		return classifyInspectError(ctx, activeKey, err)
	}
	if stored.LockID != lockID {
		return fmt.Errorf("%w: superseded by host %q (lock_id=%s)", ErrGCLocked, stored.HostID, stored.LockID)
	}
	return nil
}

func claimExpiredLockReaper(ctx context.Context, locker store.AtomicLocker, expiredLockID string, holder LockInfo, now time.Time, ttl time.Duration) (string, error) {
	if err := validateKeySegment("lock_id", expiredLockID); err != nil {
		return "", fmt.Errorf("%w: invalid expired lock_id", ErrGCLocked)
	}
	reapKey := fmt.Sprintf("locks/reap-%s.json", expiredLockID)
	if err := store.ValidateKey(reapKey); err != nil {
		return "", fmt.Errorf("%w: invalid reaper key", ErrGCLocked)
	}
	reapInfo := LockInfo{
		LockID:    holder.LockID,
		HostID:    holder.HostID,
		PID:       holder.PID,
		CreatedAt: now,
		ExpiresAt: now.Add(ttl),
	}
	reapPayload, err := json.Marshal(reapInfo)
	if err != nil {
		return "", fmt.Errorf("acquire gc lock: marshal reaper: %w", err)
	}
	if err := locker.PutIfAbsent(ctx, reapKey, bytes.NewReader(reapPayload), int64(len(reapPayload))); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		if errors.Is(err, store.ErrAlreadyExists) {
			return "", fmt.Errorf("%w: another host is reaping expired lock %s", ErrGCLocked, expiredLockID)
		}
		return "", fmt.Errorf("acquire gc lock: claim reaper %s: %w", reapKey, err)
	}
	return reapKey, nil
}

func classifyInspectError(ctx context.Context, key string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, errCorruptLock) {
		return fmt.Errorf("%w: inspect %s: %v", ErrGCLocked, key, err)
	}
	return fmt.Errorf("acquire gc lock: inspect %s: %w", key, err)
}

func readLockObjectRetry(ctx context.Context, s store.Store, key string) (LockInfo, error) {
	info, err := readLockObject(ctx, s, key)
	if err == nil || errors.Is(err, store.ErrNotFound) || !errors.Is(err, errCorruptLock) || ctx.Err() != nil {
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
	if err := ctx.Err(); err != nil {
		return LockInfo{}, err
	}
	rc, err := s.Get(ctx, key)
	if err != nil {
		return LockInfo{}, err
	}
	defer func() { _ = rc.Close() }()

	data, err := io.ReadAll(rc)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return LockInfo{}, ctxErr
		}
		return LockInfo{}, fmt.Errorf("read %s: %w", key, err)
	}
	var info LockInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return LockInfo{}, fmt.Errorf("parse %s: %w (%v)", key, errCorruptLock, err)
	}
	return info, nil
}
