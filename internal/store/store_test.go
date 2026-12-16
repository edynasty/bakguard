package store_test

import (
	"errors"
	"testing"

	"github.com/edynasty/bakguard/internal/store"
)

func TestValidateKeyAndPrefix(t *testing.T) {
	validKeys := []string{
		"repo.json",
		"blobs/sha256/ab/cd/hash",
		"manifests/host-1/snap.json",
		".hidden",
	}
	for _, k := range validKeys {
		if err := store.ValidateKey(k); err != nil {
			t.Fatalf("ValidateKey(%q) unexpected error = %v", k, err)
		}
	}

	invalidKeys := []string{
		"",
		"/",
		"/abs",
		"trailing/",
		"..",
		"../escape",
		"a/../b",
		".",
		"./a",
		"a/./b",
		"a//b",
		`a\b`,
		"nul\x00byte",
	}
	for _, k := range invalidKeys {
		if err := store.ValidateKey(k); !errors.Is(err, store.ErrInvalidKey) {
			t.Fatalf("ValidateKey(%q) error = %v, want ErrInvalidKey", k, err)
		}
	}

	validPrefixes := []string{"", "repo.json", "blobs/", "blobs/sha256/"}
	for _, p := range validPrefixes {
		if err := store.ValidatePrefix(p); err != nil {
			t.Fatalf("ValidatePrefix(%q) unexpected error = %v", p, err)
		}
	}

	invalidPrefixes := []string{"/", "/abs", "../escape", "a/../b", "a//b", `a\b`, "a\x00b"}
	for _, p := range invalidPrefixes {
		if err := store.ValidatePrefix(p); !errors.Is(err, store.ErrInvalidKey) {
			t.Fatalf("ValidatePrefix(%q) error = %v, want ErrInvalidKey", p, err)
		}
	}
}

func TestIsSyncDirType(t *testing.T) {
	for _, st := range []string{"icloud", "gdrive-sync", "onedrive-sync"} {
		if !store.IsSyncDirType(st) {
			t.Fatalf("IsSyncDirType(%q) = false, want true", st)
		}
	}
	for _, st := range []string{"", "local", "mount", "gdrive", "onedrive", "s3", "sftp", "webdav", "server", "rclone"} {
		if store.IsSyncDirType(st) {
			t.Fatalf("IsSyncDirType(%q) = true, want false", st)
		}
	}
}
