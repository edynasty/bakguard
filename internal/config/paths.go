package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Paths holds resolved filesystem locations used by bakguard.
type Paths struct {
	ConfigFile     string
	DataDir        string
	VaultDir       string
	CatalogDB      string
	CredentialsDir string
	HostIDFile     string
}

// ResolvePaths determines configuration and data paths from flags, environment
// variables (BAKGUARD_CONFIG, BAKGUARD_DATA_DIR), XDG defaults, and HOME.
func ResolvePaths(configFlag string) (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, fmt.Errorf("resolve home directory: %w", err)
	}

	configFile := strings.TrimSpace(configFlag)
	if configFile == "" {
		configFile = strings.TrimSpace(os.Getenv("BAKGUARD_CONFIG"))
	}
	if configFile == "" {
		if xdgCfg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdgCfg != "" {
			configFile = filepath.Join(expandHome(xdgCfg, home), "bakguard", "config.yaml")
		} else {
			configFile = filepath.Join(home, ".config", "bakguard", "config.yaml")
		}
	} else {
		configFile = expandHome(configFile, home)
	}
	configFile = filepath.Clean(configFile)

	dataDir := strings.TrimSpace(os.Getenv("BAKGUARD_DATA_DIR"))
	if dataDir == "" {
		if xdgData := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdgData != "" {
			dataDir = filepath.Join(expandHome(xdgData, home), "bakguard")
		} else {
			dataDir = filepath.Join(home, ".local", "share", "bakguard")
		}
	} else {
		dataDir = expandHome(dataDir, home)
	}
	dataDir = filepath.Clean(dataDir)

	return Paths{
		ConfigFile:     configFile,
		DataDir:        dataDir,
		VaultDir:       filepath.Join(dataDir, "vault"),
		CatalogDB:      filepath.Join(dataDir, "catalog.db"),
		CredentialsDir: filepath.Join(filepath.Dir(configFile), "credentials"),
		HostIDFile:     filepath.Join(dataDir, "host_id"),
	}, nil
}

// EnsureCredentialsDir creates the credentials directory with 0700 permissions.
func EnsureCredentialsDir(paths Paths) error {
	if err := os.MkdirAll(paths.CredentialsDir, 0o700); err != nil {
		return fmt.Errorf("create credentials dir: %w", err)
	}
	if err := os.Chmod(paths.CredentialsDir, 0o700); err != nil {
		return fmt.Errorf("chmod credentials dir: %w", err)
	}
	return nil
}

// LoadOrCreateHostID returns the persistent host identifier for this machine,
// generating and writing a 0600 host_id file if one does not yet exist.
func LoadOrCreateHostID(paths Paths) (string, error) {
	if data, err := os.ReadFile(paths.HostIDFile); err == nil {
		if id := strings.TrimSpace(string(data)); id != "" {
			return id, nil
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("read host_id: %w", err)
	}

	dir := filepath.Dir(paths.HostIDFile)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create host_id dir: %w", err)
	}

	id, err := generateHostID()
	if err != nil {
		return "", err
	}

	if err := writeFileAtomic(paths.HostIDFile, []byte(id+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("write host_id: %w", err)
	}
	return id, nil
}

// IsAgentMode reports whether the current invocation is running under an AI
// agent actor or BAKGUARD_AGENT_MODE environment override.
func IsAgentMode(actor string) bool {
	if env := strings.TrimSpace(os.Getenv("BAKGUARD_AGENT_MODE")); env == "1" || strings.EqualFold(env, "true") {
		return true
	}
	norm := strings.ToLower(strings.TrimSpace(actor))
	return norm == "agent" || strings.HasPrefix(norm, "agent:")
}

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return filepath.Join(home, p[2:])
	}
	return p
}

func generateHostID() (string, error) {
	hostname, err := os.Hostname()
	if err != nil || strings.TrimSpace(hostname) == "" {
		hostname = "host"
	}
	hostname = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(hostname)), ".local")
	var b strings.Builder
	lastHyphen := false
	for _, r := range hostname {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastHyphen = false
		case !lastHyphen && b.Len() > 0:
			b.WriteByte('-')
			lastHyphen = true
		}
		if b.Len() >= 24 {
			break
		}
	}
	prefix := strings.Trim(b.String(), "-")
	if prefix == "" {
		prefix = "host"
	}

	var rnd [4]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", fmt.Errorf("generate host_id entropy: %w", err)
	}
	return prefix + "-" + hex.EncodeToString(rnd[:]), nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
