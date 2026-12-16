package rclonestore

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ResolveBinary finds the rclone executable even when launched from macOS Finder (.app bundle)
// where Homebrew paths (/opt/homebrew/bin, /usr/local/bin) are absent from PATH.
func ResolveBinary(explicit string) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		return trimmed
	}
	if p, err := exec.LookPath(defaultBinary); err == nil && p != "" {
		return p
	}
	candidates := []string{
		"/opt/homebrew/bin/rclone",
		"/usr/local/bin/rclone",
		"/usr/bin/rclone",
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".local", "bin", "rclone"),
			filepath.Join(home, "bin", "rclone"),
		)
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return defaultBinary
}

// FindBinary returns the absolute path to an installed rclone binary, or "" if unavailable.
func FindBinary() string {
	resolved := ResolveBinary("")
	if resolved != defaultBinary {
		return resolved
	}
	if p, err := exec.LookPath(defaultBinary); err == nil {
		return p
	}
	return ""
}
