//go:build linux

package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func platformLogPath(home string) string {
	return filepath.Join(home, ".local", "state", "bakguard", "daemon.log")
}

// ServiceFilePath returns the systemd user unit path on Linux.
func ServiceFilePath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "systemd", "user", "bakguard-daemon.service")
}

// IsServiceInstalled reports whether the systemd user unit file exists.
func IsServiceInstalled() bool {
	p := ServiceFilePath()
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

// InstallOptions controls systemd unit generation.
type InstallOptions struct {
	BinaryPath string
	ConfigPath string
	LogPath    string
}

// InstallService writes the systemd --user service unit and enables/starts it.
func InstallService(ctx context.Context, opts InstallOptions) (string, error) {
	unitPath := ServiceFilePath()
	if unitPath == "" {
		return "", fmt.Errorf("cannot resolve systemd user unit path")
	}
	bin := strings.TrimSpace(opts.BinaryPath)
	if bin == "" {
		bin = ResolveDaemonBinary()
	}
	execStart := fmt.Sprintf("%q daemon run", bin)
	if strings.TrimSpace(opts.ConfigPath) != "" {
		execStart = fmt.Sprintf("%q --config %q daemon run", bin, strings.TrimSpace(opts.ConfigPath))
	}
	unit := fmt.Sprintf(`[Unit]
Description=BakGuard Background Sync Daemon
After=network-online.target

[Service]
Type=simple
ExecStart=%s
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
`, execStart)

	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(unitPath, []byte(unit), 0o644); err != nil {
		return "", err
	}
	_ = exec.CommandContext(ctx, "systemctl", "--user", "daemon-reload").Run()
	if out, err := exec.CommandContext(ctx, "systemctl", "--user", "enable", "--now", "bakguard-daemon.service").CombinedOutput(); err != nil {
		return unitPath, fmt.Errorf("systemctl enable failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return unitPath, nil
}

// UninstallService disables and stops the systemd --user unit and removes its file.
func UninstallService(ctx context.Context) error {
	_ = exec.CommandContext(ctx, "systemctl", "--user", "disable", "--now", "bakguard-daemon.service").Run()
	unitPath := ServiceFilePath()
	if unitPath != "" {
		if err := os.Remove(unitPath); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	_ = exec.CommandContext(ctx, "systemctl", "--user", "daemon-reload").Run()
	return nil
}
