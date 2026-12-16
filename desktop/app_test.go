package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/edynasty/bakguard/internal/appservice"
)

func TestAppAndPreviewDispatch(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg-config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "xdg-data"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "xdg-cache"))

	app := NewApp("")
	info := app.GetPlatformInfo()
	if info.OS == "" || info.Arch == "" {
		t.Fatalf("unexpected platform info: %+v", info)
	}

	catalog := app.ListConnectorCatalog()
	if len(catalog) != 12 {
		t.Fatalf("expected 12 connector types, got %d", len(catalog))
	}

	body, _ := json.Marshal(appservice.InitVaultRequest{Encrypt: true})
	res, err := dispatchPreviewMethod(app, "InitVault", body)
	if err != nil {
		t.Fatalf("dispatch InitVault: %v", err)
	}
	ov, ok := res.(*appservice.OverviewResponse)
	if !ok || !ov.Initialized || !ov.Encrypted {
		t.Fatalf("unexpected InitVault response: %#v", res)
	}

	if _, err := dispatchPreviewMethod(app, "NonExistentMethod", nil); err == nil {
		t.Fatal("expected error for unknown preview method")
	}
}
