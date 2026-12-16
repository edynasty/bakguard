package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/config"
	"gopkg.in/yaml.v3"
)

const (
	// DefaultListenAddr is the default HTTP(S) listen address for bakguard server.
	DefaultListenAddr = "127.0.0.1:8787"
	// DefaultMaxFileSize is the default maximum uncompressed blob size (1 GiB).
	DefaultMaxFileSize = config.DefaultMaxFileSize
	// DefaultGCGraceWindow is the default grace window for server GC.
	DefaultGCGraceWindow = time.Hour
	// DefaultOffloadInterval is the default periodic cloud offload interval.
	DefaultOffloadInterval = 15 * time.Minute
)

// Config configures the self-hosted BakGuard server.
type Config struct {
	ListenAddr          string              `yaml:"listen_addr" json:"listen_addr"`
	DataDir             string              `yaml:"data_dir" json:"data_dir"`
	IndexDB             string              `yaml:"index_db" json:"index_db"`
	TLSCertFile         string              `yaml:"tls_cert_file,omitempty" json:"tls_cert_file,omitempty"`
	TLSKeyFile          string              `yaml:"tls_key_file,omitempty" json:"tls_key_file,omitempty"`
	MaxFileSize         int64               `yaml:"max_file_size,omitempty" json:"max_file_size,omitempty"`
	GCGraceWindow       time.Duration       `yaml:"gc_grace_window,omitempty" json:"gc_grace_window,omitempty"`
	AtRestKeyFile       string              `yaml:"at_rest_keyfile,omitempty" json:"at_rest_keyfile,omitempty"`
	RepoKeyFile         string              `yaml:"repo_keyfile,omitempty" json:"repo_keyfile,omitempty"`
	Tokens              []TokenRule         `yaml:"tokens,omitempty" json:"tokens,omitempty"`
	Offload             []OffloadTarget     `yaml:"offload,omitempty" json:"offload,omitempty"`
	OffloadStoreBuilder OffloadStoreBuilder `yaml:"-" json:"-"`
	LogOutput           io.Writer           `yaml:"-" json:"-"`
}

// TokenRule configures one Bearer token rule with scopes and optional host isolation.
type TokenRule struct {
	Name       string   `yaml:"name" json:"name"`
	TokenHash  string   `yaml:"token_hash" json:"token_hash"`
	Scopes     []string `yaml:"scopes" json:"scopes"`
	HostPrefix string   `yaml:"host_prefix,omitempty" json:"host_prefix,omitempty"`
}

// OffloadTarget configures a downstream cloud replication target for the server.
type OffloadTarget struct {
	Name     string              `yaml:"name" json:"name"`
	Remote   config.RemoteConfig `yaml:"remote" json:"remote"`
	Interval string              `yaml:"interval,omitempty" json:"interval,omitempty"`
}

// LoadConfig reads and parses a YAML server configuration file, filling defaults.
func LoadConfig(path string) (*Config, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("load server config: empty path")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("load server config %q: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("parse server config %q: %w", path, err)
	}
	cfg.applyDefaults()
	return &cfg, nil
}

func (c *Config) applyDefaults() {
	c.ListenAddr = strings.TrimSpace(c.ListenAddr)
	if c.ListenAddr == "" {
		c.ListenAddr = DefaultListenAddr
	}
	c.DataDir = strings.TrimSpace(c.DataDir)
	c.IndexDB = strings.TrimSpace(c.IndexDB)
	if c.IndexDB == "" && c.DataDir != "" {
		c.IndexDB = filepath.Join(c.DataDir, "server-index.db")
	}
	c.TLSCertFile = strings.TrimSpace(c.TLSCertFile)
	c.TLSKeyFile = strings.TrimSpace(c.TLSKeyFile)
	c.AtRestKeyFile = strings.TrimSpace(c.AtRestKeyFile)
	c.RepoKeyFile = strings.TrimSpace(c.RepoKeyFile)
	if c.MaxFileSize <= 0 {
		c.MaxFileSize = DefaultMaxFileSize
	}
	if c.GCGraceWindow == 0 {
		c.GCGraceWindow = DefaultGCGraceWindow
	}
}

// HashToken returns the lowercase hexadecimal SHA-256 digest of raw, or "" if raw is empty.
func HashToken(raw string) string {
	if raw == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// GenerateToken generates a CSPRNG Bearer token ("bkg_<base64url>") and its SHA-256 hex digest.
func GenerateToken() (raw, sha256Hex string, err error) {
	var rnd [32]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", "", fmt.Errorf("generate token entropy: %w", err)
	}
	raw = "bkg_" + base64.RawURLEncoding.EncodeToString(rnd[:])
	return raw, HashToken(raw), nil
}
