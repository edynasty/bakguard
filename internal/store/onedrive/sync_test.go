package onedrive_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/onedrive"
	"github.com/edynasty/bakguard/internal/store/storetest"
)

func TestOneDriveSyncDiscoverAndContract(t *testing.T) {
	home := t.TempDir()
	if _, err := onedrive.DiscoverSyncRoot(home); err == nil {
		t.Fatal("DiscoverSyncRoot() without OneDrive directory must fail")
	}

	// Fallback ~/OneDrive*
	fallback := filepath.Join(home, "OneDrive - Personal")
	if err := os.MkdirAll(fallback, 0o755); err != nil {
		t.Fatalf("MkdirAll(fallback) error = %v", err)
	}
	gotFallback, err := onedrive.DiscoverSyncRoot(home)
	if err != nil {
		t.Fatalf("DiscoverSyncRoot(fallback) error = %v", err)
	}
	if want := filepath.Join(fallback, "BakGuard"); gotFallback != want {
		t.Fatalf("DiscoverSyncRoot(fallback) = %q, want %q", gotFallback, want)
	}

	// Preferred ~/Library/CloudStorage/OneDrive-*
	cloudStorage := filepath.Join(home, "Library", "CloudStorage", "OneDrive-Personal")
	if err := os.MkdirAll(cloudStorage, 0o755); err != nil {
		t.Fatalf("MkdirAll(cloudStorage) error = %v", err)
	}
	discovered, err := onedrive.DiscoverSyncRoot(home)
	if err != nil {
		t.Fatalf("DiscoverSyncRoot(CloudStorage) error = %v", err)
	}
	if want := filepath.Join(cloudStorage, "BakGuard"); discovered != want {
		t.Fatalf("DiscoverSyncRoot(CloudStorage) = %q, want %q", discovered, want)
	}

	s, err := onedrive.NewSyncStore("onedrive-desktop", discovered)
	if err != nil {
		t.Fatalf("onedrive.NewSyncStore() error = %v", err)
	}
	if s.Type() != "onedrive-sync" {
		t.Fatalf("Type() = %q, want %q", s.Type(), "onedrive-sync")
	}
	if !store.IsSyncDirType(s.Type()) {
		t.Fatalf("IsSyncDirType(%q) = false, want true", s.Type())
	}
	storetest.RunContract(t, s)
}
