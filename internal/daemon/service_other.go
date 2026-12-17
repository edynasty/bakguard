//go:build !darwin && !linux

package daemon

import (
	"context"
	"errors"
	"path/filepath"
)

func platformLogPath(home string) string {
	return filepath.Join(home, ".bakguard", "daemon.log")
}

// ServiceFilePath returns an empty string on unsupported platforms.
func ServiceFilePath() string { return "" }

// IsServiceInstalled returns false on unsupported platforms.
func IsServiceInstalled() bool { return false }

// InstallOptions controls service registration.
type InstallOptions struct {
	BinaryPath string
	ConfigPath string
	LogPath    string
}

// InstallService returns an unsupported platform error.
func InstallService(_ context.Context, _ InstallOptions) (string, error) {
	return "", errors.New("background daemon auto-start is currently supported on macOS (launchd) and Linux (systemd)")
}

// UninstallService returns an unsupported platform error.
func UninstallService(_ context.Context) error {
	return errors.New("background daemon auto-start is currently supported on macOS (launchd) and Linux (systemd)")
}
