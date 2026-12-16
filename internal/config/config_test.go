package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/bakguard/internal/config"
)

func TestResolvePathsEnvOverride(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("BAKGUARD_CONFIG", "")
	t.Setenv("BAKGUARD_DATA_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")

	defPaths, err := config.ResolvePaths("")
	if err != nil {
		t.Fatalf("ResolvePaths default failed: %v", err)
	}
	wantConfig := filepath.Join(tmpHome, ".config", "bakguard", "config.yaml")
	wantData := filepath.Join(tmpHome, ".local", "share", "bakguard")
	if defPaths.ConfigFile != wantConfig {
		t.Errorf("ConfigFile = %q, want %q", defPaths.ConfigFile, wantConfig)
	}
	if defPaths.DataDir != wantData {
		t.Errorf("DataDir = %q, want %q", defPaths.DataDir, wantData)
	}
	if defPaths.VaultDir != filepath.Join(wantData, "vault") {
		t.Errorf("VaultDir = %q, want %q", defPaths.VaultDir, filepath.Join(wantData, "vault"))
	}
	if defPaths.CatalogDB != filepath.Join(wantData, "catalog.db") {
		t.Errorf("CatalogDB = %q, want %q", defPaths.CatalogDB, filepath.Join(wantData, "catalog.db"))
	}
	if defPaths.CredentialsDir != filepath.Join(tmpHome, ".config", "bakguard", "credentials") {
		t.Errorf("CredentialsDir = %q, want %q", defPaths.CredentialsDir, filepath.Join(tmpHome, ".config", "bakguard", "credentials"))
	}
	if defPaths.HostIDFile != filepath.Join(wantData, "host_id") {
		t.Errorf("HostIDFile = %q, want %q", defPaths.HostIDFile, filepath.Join(wantData, "host_id"))
	}

	customCfg := filepath.Join(tmpHome, "custom", "my.yaml")
	customData := filepath.Join(tmpHome, "custom-data")
	t.Setenv("BAKGUARD_CONFIG", customCfg)
	t.Setenv("BAKGUARD_DATA_DIR", customData)

	envPaths, err := config.ResolvePaths("")
	if err != nil {
		t.Fatalf("ResolvePaths env override failed: %v", err)
	}
	if envPaths.ConfigFile != customCfg {
		t.Errorf("ConfigFile = %q, want %q", envPaths.ConfigFile, customCfg)
	}
	if envPaths.DataDir != customData {
		t.Errorf("DataDir = %q, want %q", envPaths.DataDir, customData)
	}
	if envPaths.VaultDir != filepath.Join(customData, "vault") {
		t.Errorf("VaultDir = %q, want %q", envPaths.VaultDir, filepath.Join(customData, "vault"))
	}
	if envPaths.CatalogDB != filepath.Join(customData, "catalog.db") {
		t.Errorf("CatalogDB = %q, want %q", envPaths.CatalogDB, filepath.Join(customData, "catalog.db"))
	}

	flagCfg := filepath.Join(tmpHome, "flag", "override.yaml")
	flagPaths, err := config.ResolvePaths(flagCfg)
	if err != nil {
		t.Fatalf("ResolvePaths flag override failed: %v", err)
	}
	if flagPaths.ConfigFile != flagCfg {
		t.Errorf("ConfigFile = %q, want %q", flagPaths.ConfigFile, flagCfg)
	}
}

func TestConfigSaveLoadRoundTripAndAllowlist(t *testing.T) {
	tmpDir := t.TempDir()
	paths := config.Paths{
		ConfigFile:     filepath.Join(tmpDir, "config", "config.yaml"),
		DataDir:        filepath.Join(tmpDir, "data"),
		VaultDir:       filepath.Join(tmpDir, "data", "vault"),
		CatalogDB:      filepath.Join(tmpDir, "data", "catalog.db"),
		CredentialsDir: filepath.Join(tmpDir, "config", "credentials"),
		HostIDFile:     filepath.Join(tmpDir, "data", "host_id"),
	}

	cfg := config.Default(paths)
	if cfg.Defaults.MaxFileSize != 1<<30 {
		t.Fatalf("default MaxFileSize = %d, want %d", cfg.Defaults.MaxFileSize, int64(1<<30))
	}
	if cfg.Defaults.RetentionClass != "working" {
		t.Fatalf("default RetentionClass = %q, want %q", cfg.Defaults.RetentionClass, "working")
	}

	cfg.Defaults.AutoSyncRemotes = []string{"nas"}
	cfg.UpsertRemote(config.RemoteConfig{
		Name:            "nas",
		Type:            "sftp",
		Host:            "nas.local",
		Port:            22,
		User:            "backup",
		Path:            "/srv/bakguard",
		KeyPath:         filepath.Join(paths.CredentialsDir, "nas_ed25519"),
		Encrypt:         true,
		TrustPrivate:    true,
		ForceSingleHost: false,
		RetentionOverrides: map[string]string{
			"working": "30d",
		},
	})
	// Update existing remote via UpsertRemote.
	cfg.UpsertRemote(config.RemoteConfig{
		Name:            "nas",
		Type:            "sftp",
		Host:            "nas.internal",
		Port:            2222,
		User:            "backup",
		Path:            "/srv/bakguard",
		Encrypt:         true,
		ForceSingleHost: true,
		RetentionOverrides: map[string]string{
			"working": "45d",
		},
	})

	if len(cfg.Remotes) != 1 {
		t.Fatalf("len(Remotes) = %d, want 1", len(cfg.Remotes))
	}

	if err := config.Save(paths.ConfigFile, cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	loaded, err := config.Load(paths.ConfigFile)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.Defaults.MaxFileSize != 1<<30 {
		t.Errorf("loaded MaxFileSize = %d, want %d", loaded.Defaults.MaxFileSize, int64(1<<30))
	}
	if loaded.Local.Path != paths.VaultDir {
		t.Errorf("loaded Local.Path = %q, want %q", loaded.Local.Path, paths.VaultDir)
	}

	got, ok := loaded.GetRemote("nas")
	if !ok {
		t.Fatal("GetRemote(nas) = false, want true")
	}
	if got.Host != "nas.internal" || got.Port != 2222 || !got.ForceSingleHost {
		t.Errorf("unexpected remote loaded: %+v", got)
	}
	if got.RetentionOverrides["working"] != "45d" {
		t.Errorf("RetentionOverrides[working] = %q, want %q", got.RetentionOverrides["working"], "45d")
	}

	if _, ok := loaded.GetRemote("unknown"); ok {
		t.Error("GetRemote(unknown) = true, want false")
	}
	if !loaded.RemoveRemote("nas") {
		t.Error("RemoveRemote(nas) = false, want true")
	}
	if loaded.RemoveRemote("nas") {
		t.Error("second RemoveRemote(nas) = true, want false")
	}
}

func TestIsAgentMode(t *testing.T) {
	t.Setenv("BAKGUARD_AGENT_MODE", "")

	if config.IsAgentMode("human") {
		t.Error("IsAgentMode(human) = true, want false")
	}
	if config.IsAgentMode("") {
		t.Error("IsAgentMode(\"\") = true, want false")
	}
	if !config.IsAgentMode("agent:antigravity") {
		t.Error("IsAgentMode(agent:antigravity) = false, want true")
	}
	if !config.IsAgentMode("AGENT:claude") {
		t.Error("IsAgentMode(AGENT:claude) = false, want true")
	}

	t.Setenv("BAKGUARD_AGENT_MODE", "1")
	if !config.IsAgentMode("human") {
		t.Error("IsAgentMode(human) with BAKGUARD_AGENT_MODE=1 = false, want true")
	}
}

func TestRedactAndSanitizedCopy(t *testing.T) {
	out := config.Redact("failed connecting with secret-token-123 and short", "", "short", "secret-token-123")
	if strings.Contains(out, "secret-token-123") || strings.Contains(out, "short") {
		t.Fatalf("Redact leaked secret: %q", out)
	}
	if out != "failed connecting with [REDACTED] and [REDACTED]" {
		t.Fatalf("Redact = %q, want %q", out, "failed connecting with [REDACTED] and [REDACTED]")
	}

	cfg := &config.Config{
		Version: 1,
		Local:   config.LocalConfig{Path: "/tmp/vault"},
		Defaults: config.DefaultsConfig{
			RetentionClass:  "working",
			MaxFileSize:     1 << 30,
			AutoSyncRemotes: []string{"gdrive"},
			DefaultExcludes: []string{".git"},
		},
		Remotes: []config.RemoteConfig{
			{
				Name:         "gdrive",
				Type:         "gdrive",
				ClientID:     "client-id-pub",
				ClientSecret: "super-secret-oauth",
				RetentionOverrides: map[string]string{
					"working": "30d",
				},
			},
			{
				Name:      "aio",
				Type:      "server",
				ServerURL: "https://alice:serverpass@bak.example.com:8443",
				Endpoint:  "https://bob:s3pass@s3.example.com",
			},
		},
	}

	sanitized := cfg.SanitizedCopy()
	if sanitized == cfg {
		t.Fatal("SanitizedCopy returned same pointer")
	}
	if sanitized.Remotes[0].ClientSecret == "super-secret-oauth" {
		t.Errorf("ClientSecret was not redacted: %q", sanitized.Remotes[0].ClientSecret)
	}
	if strings.Contains(sanitized.Remotes[1].ServerURL, "serverpass") {
		t.Errorf("ServerURL password was not redacted: %q", sanitized.Remotes[1].ServerURL)
	}
	if strings.Contains(sanitized.Remotes[1].Endpoint, "s3pass") {
		t.Errorf("Endpoint password was not redacted: %q", sanitized.Remotes[1].Endpoint)
	}

	// Ensure original Config was not mutated.
	if cfg.Remotes[0].ClientSecret != "super-secret-oauth" {
		t.Errorf("original ClientSecret mutated: %q", cfg.Remotes[0].ClientSecret)
	}
	if !strings.Contains(cfg.Remotes[1].ServerURL, "serverpass") {
		t.Errorf("original ServerURL mutated: %q", cfg.Remotes[1].ServerURL)
	}

	// Ensure deep copy isolation for slices and maps.
	sanitized.Remotes[0].RetentionOverrides["working"] = "999d"
	if cfg.Remotes[0].RetentionOverrides["working"] != "30d" {
		t.Error("mutating sanitized RetentionOverrides mutated original")
	}
}

func TestLoadOrCreateHostIDStable(t *testing.T) {
	tmpDir := t.TempDir()
	paths := config.Paths{
		ConfigFile:     filepath.Join(tmpDir, "config", "config.yaml"),
		DataDir:        filepath.Join(tmpDir, "data"),
		VaultDir:       filepath.Join(tmpDir, "data", "vault"),
		CatalogDB:      filepath.Join(tmpDir, "data", "catalog.db"),
		CredentialsDir: filepath.Join(tmpDir, "config", "credentials"),
		HostIDFile:     filepath.Join(tmpDir, "data", "host_id"),
	}

	if err := config.EnsureCredentialsDir(paths); err != nil {
		t.Fatalf("EnsureCredentialsDir failed: %v", err)
	}
	credInfo, err := os.Stat(paths.CredentialsDir)
	if err != nil {
		t.Fatalf("stat credentials dir failed: %v", err)
	}
	if credInfo.Mode().Perm() != 0o700 {
		t.Errorf("CredentialsDir mode = %o, want 0700", credInfo.Mode().Perm())
	}

	id1, err := config.LoadOrCreateHostID(paths)
	if err != nil {
		t.Fatalf("first LoadOrCreateHostID failed: %v", err)
	}
	if id1 == "" {
		t.Fatal("LoadOrCreateHostID returned empty ID")
	}

	info, err := os.Stat(paths.HostIDFile)
	if err != nil {
		t.Fatalf("stat host_id failed: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("HostIDFile mode = %o, want 0600", info.Mode().Perm())
	}

	id2, err := config.LoadOrCreateHostID(paths)
	if err != nil {
		t.Fatalf("second LoadOrCreateHostID failed: %v", err)
	}
	if id1 != id2 {
		t.Errorf("host_id not stable: first=%q second=%q", id1, id2)
	}
}
