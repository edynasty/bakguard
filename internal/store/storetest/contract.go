package storetest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/edynasty/bakguard/internal/store"
)

// RunContract executes the standard behavioral contract suite against s.
func RunContract(t *testing.T, s store.Store) {
	t.Helper()
	ctx := context.Background()

	if s.Name() == "" {
		t.Fatal("store Name() must not be empty")
	}
	if s.Type() == "" {
		t.Fatal("store Type() must not be empty")
	}

	if store.IsSyncDirType(s.Type()) {
		if _, ok := s.(store.AtomicLocker); ok {
			t.Fatalf("sync-dir store %q must not implement store.AtomicLocker", s.Type())
		}
	}

	t.Run("Ping", func(t *testing.T) {
		if err := s.Ping(ctx); err != nil {
			t.Fatalf("Ping() error = %v", err)
		}
	})

	t.Run("PutGetStatOverwriteDelete", func(t *testing.T) {
		key := "blobs/sha256/ab/cd/test-object"
		t.Cleanup(func() { _ = s.Delete(ctx, key) })

		payload1 := []byte("hello bakguard contract payload v1")
		if err := s.Put(ctx, key, bytes.NewReader(payload1), int64(len(payload1))); err != nil {
			t.Fatalf("Put(v1) error = %v", err)
		}

		rc, err := s.Get(ctx, key)
		if err != nil {
			t.Fatalf("Get(v1) error = %v", err)
		}
		got1, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("ReadAll(v1) error = %v", err)
		}
		if !bytes.Equal(got1, payload1) {
			t.Fatalf("Get(v1) = %q, want %q", got1, payload1)
		}

		info, err := s.Stat(ctx, key)
		if err != nil {
			t.Fatalf("Stat(v1) error = %v", err)
		}
		if info.Key != key {
			t.Fatalf("Stat().Key = %q, want %q", info.Key, key)
		}
		if info.Size != int64(len(payload1)) {
			t.Fatalf("Stat().Size = %d, want %d", info.Size, len(payload1))
		}
		if info.ModTime.IsZero() {
			t.Fatal("Stat().ModTime must not be zero")
		}

		// Overwrite with shorter payload to catch missing truncation.
		payload2 := []byte("short-v2")
		if err := s.Put(ctx, key, bytes.NewReader(payload2), int64(len(payload2))); err != nil {
			t.Fatalf("Put(v2) error = %v", err)
		}

		rc2, err := s.Get(ctx, key)
		if err != nil {
			t.Fatalf("Get(v2) error = %v", err)
		}
		got2, err := io.ReadAll(rc2)
		_ = rc2.Close()
		if err != nil {
			t.Fatalf("ReadAll(v2) error = %v", err)
		}
		if !bytes.Equal(got2, payload2) {
			t.Fatalf("Get(v2) = %q, want %q", got2, payload2)
		}

		info2, err := s.Stat(ctx, key)
		if err != nil {
			t.Fatalf("Stat(v2) error = %v", err)
		}
		if info2.Size != int64(len(payload2)) {
			t.Fatalf("Stat(v2).Size = %d, want %d", info2.Size, len(payload2))
		}

		if err := s.Delete(ctx, key); err != nil {
			t.Fatalf("Delete() error = %v", err)
		}
		if _, err := s.Get(ctx, key); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("Get() after Delete error = %v, want ErrNotFound", err)
		}
		if _, err := s.Stat(ctx, key); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("Stat() after Delete error = %v, want ErrNotFound", err)
		}
		if err := s.Delete(ctx, key); err != nil && !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("second Delete() error = %v, want nil or ErrNotFound", err)
		}

		// Empty (0-byte) object round-trip.
		emptyKey := "empty-object"
		t.Cleanup(func() { _ = s.Delete(ctx, emptyKey) })
		if err := s.Put(ctx, emptyKey, bytes.NewReader(nil), 0); err != nil {
			t.Fatalf("Put(empty) error = %v", err)
		}
		emptyRC, err := s.Get(ctx, emptyKey)
		if err != nil {
			t.Fatalf("Get(empty) error = %v", err)
		}
		emptyGot, err := io.ReadAll(emptyRC)
		_ = emptyRC.Close()
		if err != nil {
			t.Fatalf("ReadAll(empty) error = %v", err)
		}
		if len(emptyGot) != 0 {
			t.Fatalf("Get(empty) len = %d, want 0", len(emptyGot))
		}
		emptyInfo, err := s.Stat(ctx, emptyKey)
		if err != nil {
			t.Fatalf("Stat(empty) error = %v", err)
		}
		if emptyInfo.Size != 0 {
			t.Fatalf("Stat(empty).Size = %d, want 0", emptyInfo.Size)
		}
		_ = s.Delete(ctx, emptyKey)
	})

	t.Run("ListPrefixAndSorting", func(t *testing.T) {
		keys := []string{
			"manifests/host-a/snap-2.json",
			"manifests/host-a/snap-1.json",
			"manifests/host-b/snap-3.json",
			"repo.json",
		}
		for _, k := range keys {
			k := k
			t.Cleanup(func() { _ = s.Delete(ctx, k) })
			if err := s.Put(ctx, k, bytes.NewReader([]byte(k)), int64(len(k))); err != nil {
				t.Fatalf("Put(%q) error = %v", k, err)
			}
		}

		all, err := s.List(ctx, "")
		if err != nil {
			t.Fatalf("List(\"\") error = %v", err)
		}
		var gotAll []string
		for _, obj := range all {
			gotAll = append(gotAll, obj.Key)
		}
		wantAll := []string{
			"manifests/host-a/snap-1.json",
			"manifests/host-a/snap-2.json",
			"manifests/host-b/snap-3.json",
			"repo.json",
		}
		if !slices.Equal(gotAll, wantAll) {
			t.Fatalf("List(\"\") keys = %v, want %v", gotAll, wantAll)
		}

		filtered, err := s.List(ctx, "manifests/host-a/")
		if err != nil {
			t.Fatalf("List(\"manifests/host-a/\") error = %v", err)
		}
		var gotFiltered []string
		for _, obj := range filtered {
			gotFiltered = append(gotFiltered, obj.Key)
		}
		wantFiltered := []string{
			"manifests/host-a/snap-1.json",
			"manifests/host-a/snap-2.json",
		}
		if !slices.Equal(gotFiltered, wantFiltered) {
			t.Fatalf("List(\"manifests/host-a/\") = %v, want %v", gotFiltered, wantFiltered)
		}

		empty, err := s.List(ctx, "does-not-exist/")
		if err != nil {
			t.Fatalf("List(nonexistent) error = %v", err)
		}
		if len(empty) != 0 {
			t.Fatalf("List(nonexistent) = %v, want empty", empty)
		}
	})

	t.Run("InvalidKeys", func(t *testing.T) {
		badKeys := []string{
			"",
			"/abs",
			"../escape",
			"a/../b",
			"a/./b",
			"a//b",
			"trailing/",
			`a\b`,
			"nul\x00byte",
		}
		for _, k := range badKeys {
			if err := s.Put(ctx, k, bytes.NewReader([]byte("x")), 1); !errors.Is(err, store.ErrInvalidKey) {
				t.Fatalf("Put(%q) error = %v, want ErrInvalidKey", k, err)
			}
			if _, err := s.Get(ctx, k); !errors.Is(err, store.ErrInvalidKey) {
				t.Fatalf("Get(%q) error = %v, want ErrInvalidKey", k, err)
			}
			if _, err := s.Stat(ctx, k); !errors.Is(err, store.ErrInvalidKey) {
				t.Fatalf("Stat(%q) error = %v, want ErrInvalidKey", k, err)
			}
			if err := s.Delete(ctx, k); !errors.Is(err, store.ErrInvalidKey) {
				t.Fatalf("Delete(%q) error = %v, want ErrInvalidKey", k, err)
			}
		}
	})

	if locker, ok := s.(store.AtomicLocker); ok {
		t.Run("AtomicLockerPutIfAbsent", func(t *testing.T) {
			lockKey := "locks/gc-test-lock.json"
			t.Cleanup(func() { _ = s.Delete(ctx, lockKey) })

			first := []byte(`{"lock_id":"1"}`)
			if err := locker.PutIfAbsent(ctx, lockKey, bytes.NewReader(first), int64(len(first))); err != nil {
				t.Fatalf("first PutIfAbsent() error = %v", err)
			}

			second := []byte(`{"lock_id":"2"}`)
			if err := locker.PutIfAbsent(ctx, lockKey, bytes.NewReader(second), int64(len(second))); !errors.Is(err, store.ErrAlreadyExists) {
				t.Fatalf("second PutIfAbsent() error = %v, want ErrAlreadyExists", err)
			}

			rc, err := s.Get(ctx, lockKey)
			if err != nil {
				t.Fatalf("Get(lockKey) error = %v", err)
			}
			got, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				t.Fatalf("ReadAll(lockKey) error = %v", err)
			}
			if !bytes.Equal(got, first) {
				t.Fatalf("lock content = %q, want %q", got, first)
			}

			if err := locker.PutIfAbsent(ctx, "../bad-lock", bytes.NewReader(first), int64(len(first))); !errors.Is(err, store.ErrInvalidKey) {
				t.Fatalf("PutIfAbsent(invalid) error = %v, want ErrInvalidKey", err)
			}
		})
	}
}
