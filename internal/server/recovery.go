package server

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/crypto"
)

const recoveryKitSchemaVersion = 1

// RecoveryKit captures disaster-recovery remote configurations and key metadata
// without server Bearer tokens or unrelated secrets.
type RecoveryKit struct {
	SchemaVersion  int                     `json:"schema_version"`
	GeneratedAt    time.Time               `json:"generated_at"`
	AtRestKey      *RecoveryKeyInfo        `json:"at_rest_key,omitempty"`
	RepoKey        *RecoveryKeyInfo        `json:"repo_key,omitempty"`
	OffloadTargets []RecoveryOffloadTarget `json:"offload_targets"`
}

// RecoveryKeyInfo stores a 32-byte DEK identifier and base64 material needed for recovery.
type RecoveryKeyInfo struct {
	KeyID  string `json:"key_id"`
	DEKB64 string `json:"dek_b64,omitempty"`
	Source string `json:"source,omitempty"`
}

// RecoveryOffloadTarget records a sanitized cloud offload remote and its recovery key info.
type RecoveryOffloadTarget struct {
	Name          string              `json:"name"`
	Interval      string              `json:"interval,omitempty"`
	Remote        config.RemoteConfig `json:"remote"`
	Key           *RecoveryKeyInfo    `json:"key,omitempty"`
	PassphraseEnv string              `json:"passphrase_env,omitempty"`
}

// ExportRecoveryKit writes a 0600 JSON disaster-recovery kit for cfg's offload
// cloud targets and encryption keys atomically to outPath.
func ExportRecoveryKit(cfg Config, outPath string) error {
	outPath = strings.TrimSpace(outPath)
	if outPath == "" {
		return errors.New("export recovery kit: output path is required")
	}

	kit := RecoveryKit{
		SchemaVersion:  recoveryKitSchemaVersion,
		GeneratedAt:    time.Now().UTC(),
		OffloadTargets: make([]RecoveryOffloadTarget, 0, len(cfg.Offload)),
	}

	if kf := strings.TrimSpace(cfg.AtRestKeyFile); kf != "" {
		ki, err := loadRecoveryKeyInfo(kf)
		if err != nil {
			return fmt.Errorf("export recovery kit: at_rest_keyfile: %w", err)
		}
		kit.AtRestKey = ki
	}
	if kf := strings.TrimSpace(cfg.RepoKeyFile); kf != "" {
		ki, err := loadRecoveryKeyInfo(kf)
		if err != nil {
			return fmt.Errorf("export recovery kit: repo_keyfile: %w", err)
		}
		kit.RepoKey = ki
	}

	for i, target := range cfg.Offload {
		sanitizedCfg := (&config.Config{Remotes: []config.RemoteConfig{target.Remote}}).SanitizedCopy()
		sanitizedRemote := sanitizedCfg.Remotes[0]

		recTarget := RecoveryOffloadTarget{
			Name:          target.Name,
			Interval:      target.Interval,
			Remote:        sanitizedRemote,
			PassphraseEnv: strings.TrimSpace(target.Remote.PassphraseEnv),
		}
		if kf := strings.TrimSpace(target.Remote.KeyFile); kf != "" {
			ki, err := loadRecoveryKeyInfo(kf)
			if err != nil {
				return fmt.Errorf("export recovery kit: offload[%d] (%q) key_file: %w", i, target.Name, err)
			}
			recTarget.Key = ki
		}
		kit.OffloadTargets = append(kit.OffloadTargets, recTarget)
	}

	data, err := json.MarshalIndent(kit, "", "  ")
	if err != nil {
		return fmt.Errorf("export recovery kit: marshal json: %w", err)
	}
	data = append(data, '\n')

	if err := writeFileAtomic(outPath, data, 0o600); err != nil {
		return fmt.Errorf("export recovery kit: %w", err)
	}
	return nil
}

func loadRecoveryKeyInfo(keyFilePath string) (*RecoveryKeyInfo, error) {
	dek, err := crypto.LoadKeyFile(keyFilePath)
	if err != nil {
		return nil, err
	}
	defer clear(dek)

	return &RecoveryKeyInfo{
		KeyID:  crypto.KeyID(dek),
		DEKB64: base64.StdEncoding.EncodeToString(dek),
		Source: keyFilePath,
	}, nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create directory %q: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".tmp-recovery-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename recovery kit: %w", err)
	}
	cleanup = false
	return nil
}
