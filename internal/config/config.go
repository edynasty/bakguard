package config

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

const (
	// DefaultRetentionClass is the default snapshot retention tier.
	DefaultRetentionClass = "working"
	// DefaultMaxFileSize is the 1 GiB soft safety cap per file.
	DefaultMaxFileSize int64 = 1 << 30
	// DefaultDaemonIntervalSeconds is the default background sync interval (5 minutes).
	DefaultDaemonIntervalSeconds = 300
	// MinDaemonIntervalSeconds prevents overly aggressive background polling.
	MinDaemonIntervalSeconds = 30
	// DefaultDaemonConcurrency is the default concurrent upload worker pool size.
	DefaultDaemonConcurrency = 4
	// MinDaemonConcurrency is the minimum allowed concurrent upload worker pool size.
	MinDaemonConcurrency = 1
	// MaxDaemonConcurrency is the maximum allowed concurrent upload worker pool size.
	MaxDaemonConcurrency = 16
)

// Config represents the persisted bakguard configuration file.
type Config struct {
	Version      int            `yaml:"version"`
	Local        LocalConfig    `yaml:"local"`
	Defaults     DefaultsConfig `yaml:"defaults"`
	Daemon       DaemonConfig   `yaml:"daemon,omitempty"`
	Network      NetworkConfig  `yaml:"network,omitempty"`
	RoutingRules []RoutingRule  `yaml:"routing_rules,omitempty"`
	Remotes      []RemoteConfig `yaml:"remotes,omitempty"`
}

// NetworkConfig stores optional network transport settings shared by CLI, App, and daemon.
type NetworkConfig struct {
	Proxy ProxyConfig `yaml:"proxy,omitempty" json:"proxy,omitempty"`
}

// ProxyConfig configures outbound HTTP/HTTPS/SOCKS5 proxy behavior.
// Mode must be "system" (default), "manual", or "direct".
type ProxyConfig struct {
	Mode    string `yaml:"mode,omitempty" json:"mode"`
	URL     string `yaml:"url,omitempty" json:"url,omitempty"`
	NoProxy string `yaml:"no_proxy,omitempty" json:"no_proxy,omitempty"`
}

// EffectiveProxy returns a normalized ProxyConfig (empty/unknown mode defaults to "system").
func (c *Config) EffectiveProxy() ProxyConfig {
	if c == nil {
		return ProxyConfig{Mode: "system"}
	}
	pc := c.Network.Proxy
	switch pc.Mode {
	case "manual", "direct", "system":
	default:
		pc.Mode = "system"
	}
	return pc
}

// DaemonConfig configures the optional background sync daemon (LaunchAgent / systemd).
type DaemonConfig struct {
	IntervalSeconds int   `yaml:"interval_seconds,omitempty" json:"interval_seconds"`
	PullIndex       *bool `yaml:"pull_index,omitempty" json:"pull_index,omitempty"`
	Concurrency     int   `yaml:"concurrency,omitempty" json:"concurrency,omitempty"`
}

// EffectiveDaemonConcurrency returns the normalized upload concurrency queue size (1..16).
func (c *Config) EffectiveDaemonConcurrency() int {
	if c == nil || c.Daemon.Concurrency <= 0 {
		return DefaultDaemonConcurrency
	}
	if c.Daemon.Concurrency < MinDaemonConcurrency {
		return MinDaemonConcurrency
	}
	if c.Daemon.Concurrency > MaxDaemonConcurrency {
		return MaxDaemonConcurrency
	}
	return c.Daemon.Concurrency
}

// EffectiveDaemonIntervalSeconds returns the normalized background sync interval in seconds.
func (c *Config) EffectiveDaemonIntervalSeconds() int {
	if c == nil || c.Daemon.IntervalSeconds <= 0 {
		return DefaultDaemonIntervalSeconds
	}
	if c.Daemon.IntervalSeconds < MinDaemonIntervalSeconds {
		return MinDaemonIntervalSeconds
	}
	return c.Daemon.IntervalSeconds
}

// EffectiveDaemonPullIndex reports whether the background daemon should also pull remote-only indexes.
func (c *Config) EffectiveDaemonPullIndex() bool {
	if c == nil || c.Daemon.PullIndex == nil {
		return true
	}
	return *c.Daemon.PullIndex
}

// LocalConfig configures the local CAS vault.
type LocalConfig struct {
	Path          string `yaml:"path"`
	Encrypt       bool   `yaml:"encrypt,omitempty"`
	KeyFile       string `yaml:"key_file,omitempty"`
	PassphraseEnv string `yaml:"passphrase_env,omitempty"`
}

// DefaultsConfig stores default backup behavior, landing target, and limits.
type DefaultsConfig struct {
	RetentionClass  string   `yaml:"retention_class"`
	MaxFileSize     int64    `yaml:"max_file_size"`
	PrimaryTarget   string   `yaml:"primary_target,omitempty"`
	KeepLocalCopy   *bool    `yaml:"keep_local_copy,omitempty"`
	AutoSyncRemotes []string `yaml:"auto_sync_remotes,omitempty"`
	DefaultExcludes []string `yaml:"default_excludes,omitempty"`
}

// RoutingRule defines a user-managed rule deciding where matching Agent backups land.
type RoutingRule struct {
	ID             string   `yaml:"id" json:"id"`
	Name           string   `yaml:"name" json:"name"`
	Enabled        bool     `yaml:"enabled" json:"enabled"`
	PathGlob       string   `yaml:"path_glob,omitempty" json:"path_glob,omitempty"`
	Project        string   `yaml:"project,omitempty" json:"project,omitempty"`
	RetentionClass string   `yaml:"retention_class,omitempty" json:"retention_class,omitempty"`
	SensitiveOnly  bool     `yaml:"sensitive_only,omitempty" json:"sensitive_only,omitempty"`
	Target         string   `yaml:"target" json:"target"`
	KeepLocalCopy  bool     `yaml:"keep_local_copy" json:"keep_local_copy"`
	ReplicateTo    []string `yaml:"replicate_to,omitempty" json:"replicate_to,omitempty"`
}

// RemoteConfig defines a pre-registered remote target in the allowlist.
type RemoteConfig struct {
	Name               string            `yaml:"name"`
	Type               string            `yaml:"type"`
	Path               string            `yaml:"path,omitempty"`
	Endpoint           string            `yaml:"endpoint,omitempty"`
	Bucket             string            `yaml:"bucket,omitempty"`
	Region             string            `yaml:"region,omitempty"`
	Prefix             string            `yaml:"prefix,omitempty"`
	Host               string            `yaml:"host,omitempty"`
	Port               int               `yaml:"port,omitempty"`
	User               string            `yaml:"user,omitempty"`
	KeyPath            string            `yaml:"key_path,omitempty"`
	ServerURL          string            `yaml:"server_url,omitempty"`
	TokenEnv           string            `yaml:"token_env,omitempty"`
	TokenFile          string            `yaml:"token_file,omitempty"`
	Username           string            `yaml:"username,omitempty"`
	PasswordEnv        string            `yaml:"password_env,omitempty"`
	PasswordFile       string            `yaml:"password_file,omitempty"`
	AccountType        string            `yaml:"account_type,omitempty"`
	TenantID           string            `yaml:"tenant_id,omitempty"`
	Scope              string            `yaml:"scope,omitempty"`
	ClientID           string            `yaml:"client_id,omitempty"`
	ClientSecret       string            `yaml:"client_secret,omitempty"`
	RcloneRemote       string            `yaml:"rclone_remote,omitempty"`
	Encrypt            bool              `yaml:"encrypt,omitempty"`
	KeyFile            string            `yaml:"key_file,omitempty"`
	PassphraseEnv      string            `yaml:"passphrase_env,omitempty"`
	TrustPrivate       bool              `yaml:"trust_private,omitempty"`
	ForceSingleHost    bool              `yaml:"force_single_host,omitempty"`
	RetentionOverrides map[string]string `yaml:"retention_overrides,omitempty"`
}

// Default constructs a Config populated with safe default values for paths.
func Default(paths Paths) *Config {
	return &Config{
		Version: 1,
		Local: LocalConfig{
			Path: paths.VaultDir,
		},
		Defaults: DefaultsConfig{
			RetentionClass: DefaultRetentionClass,
			MaxFileSize:    DefaultMaxFileSize,
			DefaultExcludes: []string{
				".git",
				"node_modules",
				"vendor",
				".venv",
				"target",
				"dist",
			},
		},
	}
}

// Load reads and parses a YAML config file, filling omitted default values.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %q: %w", path, err)
	}
	if cfg.Version == 0 {
		cfg.Version = 1
	}
	if cfg.Defaults.RetentionClass == "" {
		cfg.Defaults.RetentionClass = DefaultRetentionClass
	}
	if cfg.Defaults.MaxFileSize <= 0 {
		cfg.Defaults.MaxFileSize = DefaultMaxFileSize
	}
	return &cfg, nil
}

// Save writes cfg as YAML to path with 0700 parent directory and 0600 file mode.
func Save(path string, cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("save config: nil config")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return fmt.Errorf("write config %q: %w", path, err)
	}
	return nil
}

// GetRemote looks up a registered remote by name in the allowlist.
func (c *Config) GetRemote(name string) (RemoteConfig, bool) {
	if c == nil {
		return RemoteConfig{}, false
	}
	for _, r := range c.Remotes {
		if r.Name == name {
			return r, true
		}
	}
	return RemoteConfig{}, false
}

// UpsertRemote inserts r or updates an existing remote with the same Name.
func (c *Config) UpsertRemote(r RemoteConfig) {
	if c == nil {
		return
	}
	for i := range c.Remotes {
		if c.Remotes[i].Name == r.Name {
			c.Remotes[i] = r
			return
		}
	}
	c.Remotes = append(c.Remotes, r)
}

// RemoveRemote deletes the named remote from the allowlist and reports whether
// an entry was removed.
func (c *Config) RemoveRemote(name string) bool {
	if c == nil {
		return false
	}
	for i := range c.Remotes {
		if c.Remotes[i].Name == name {
			c.Remotes = append(c.Remotes[:i], c.Remotes[i+1:]...)
			return true
		}
	}
	return false
}
