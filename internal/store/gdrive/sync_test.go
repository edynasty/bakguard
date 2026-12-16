package gdrive_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/gdrive"
	"github.com/edynasty/bakguard/internal/store/storetest"
)

func TestGDriveSyncDiscoverAndContract(t *testing.T) {
	home := t.TempDir()
	if _, err := gdrive.DiscoverSyncRoot(home); err == nil {
		t.Fatal("DiscoverSyncRoot() without Google Drive directory must fail")
	}

	// Fallback ~/Google Drive
	fallback := filepath.Join(home, "Google Drive")
	if err := os.MkdirAll(fallback, 0o755); err != nil {
		t.Fatalf("MkdirAll(fallback) error = %v", err)
	}
	gotFallback, err := gdrive.DiscoverSyncRoot(home)
	if err != nil {
		t.Fatalf("DiscoverSyncRoot(fallback) error = %v", err)
	}
	if want := filepath.Join(fallback, "BakGuard"); gotFallback != want {
		t.Fatalf("DiscoverSyncRoot(fallback) = %q, want %q", gotFallback, want)
	}

	// Preferred ~/Library/CloudStorage/GoogleDrive-* (with My Drive subdir)
	cloudStorage := filepath.Join(home, "Library", "CloudStorage", "GoogleDrive-user@example.com", "My Drive")
	if err := os.MkdirAll(cloudStorage, 0o755); err != nil {
		t.Fatalf("MkdirAll(cloudStorage) error = %v", err)
	}
	discovered, err := gdrive.DiscoverSyncRoot(home)
	if err != nil {
		t.Fatalf("DiscoverSyncRoot(CloudStorage) error = %v", err)
	}
	if want := filepath.Join(cloudStorage, "BakGuard"); discovered != want {
		t.Fatalf("DiscoverSyncRoot(CloudStorage) = %q, want %q", discovered, want)
	}

	s, err := gdrive.NewSyncStore("gdrive-desktop", discovered)
	if err != nil {
		t.Fatalf("gdrive.NewSyncStore() error = %v", err)
	}
	if s.Type() != "gdrive-sync" {
		t.Fatalf("Type() = %q, want %q", s.Type(), "gdrive-sync")
	}
	if !store.IsSyncDirType(s.Type()) {
		t.Fatalf("IsSyncDirType(%q) = false, want true", s.Type())
	}
	storetest.RunContract(t, s)
}
