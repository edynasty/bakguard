//go:build darwin

package daemon

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func platformLogPath(home string) string {
	return filepath.Join(home, "Library", "Logs", "BakGuard", "daemon.log")
}

// ServiceFilePath returns the user LaunchAgent plist path on macOS.
func ServiceFilePath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, "Library", "LaunchAgents", ServiceLabel+".plist")
}

// IsServiceInstalled reports whether the BakGuard LaunchAgent plist is installed.
func IsServiceInstalled() bool {
	p := ServiceFilePath()
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

// InstallOptions controls LaunchAgent generation and loading.
type InstallOptions struct {
	BinaryPath string
	ConfigPath string
	LogPath    string
}

// RenderLaunchAgentPlist produces a valid macOS launchd plist XML document.
func RenderLaunchAgentPlist(opts InstallOptions) (string, error) {
	bin := strings.TrimSpace(opts.BinaryPath)
	if bin == "" {
		bin = ResolveDaemonBinary()
	}
	logPath := strings.TrimSpace(opts.LogPath)
	if logPath == "" {
		logPath = DefaultLogPath()
	}
	home, _ := os.UserHomeDir()
	pathParts := []string{
		"/opt/homebrew/bin",
		"/usr/local/bin",
		"/usr/bin",
		"/bin",
		"/usr/sbin",
		"/sbin",
	}
	if home != "" {
		pathParts = append([]string{filepath.Join(home, "go", "bin"), filepath.Join(home, ".local", "bin")}, pathParts...)
	}

	args := []string{bin}
	if strings.TrimSpace(opts.ConfigPath) != "" {
		args = append(args, "--config", strings.TrimSpace(opts.ConfigPath))
	}
	args = append(args, "daemon", "run")

	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString(`<plist version="1.0">` + "\n")
	b.WriteString(`<dict>` + "\n")
	writePlistKey(&b, "Label", ServiceLabel)
	b.WriteString("\t<key>ProgramArguments</key>\n\t<array>\n")
	for _, a := range args {
		b.WriteString("\t\t<string>")
		_ = xml.EscapeText(&b, []byte(a))
		b.WriteString("</string>\n")
	}
	b.WriteString("\t</array>\n")
	b.WriteString("\t<key>RunAtLoad</key>\n\t<true/>\n")
	b.WriteString("\t<key>KeepAlive</key>\n\t<dict>\n\t\t<key>SuccessfulExit</key>\n\t\t<false/>\n\t</dict>\n")
	writePlistKey(&b, "ProcessType", "Background")
	writePlistKey(&b, "StandardOutPath", logPath)
	writePlistKey(&b, "StandardErrorPath", logPath)
	b.WriteString("\t<key>EnvironmentVariables</key>\n\t<dict>\n")
	if home != "" {
		b.WriteString("\t\t<key>HOME</key>\n\t\t<string>")
		_ = xml.EscapeText(&b, []byte(home))
		b.WriteString("</string>\n")
	}
	b.WriteString("\t\t<key>PATH</key>\n\t\t<string>")
	_ = xml.EscapeText(&b, []byte(strings.Join(pathParts, ":")))
	b.WriteString("</string>\n")
	b.WriteString("\t</dict>\n")
	b.WriteString("</dict>\n</plist>\n")
	return b.String(), nil
}

func writePlistKey(b *bytes.Buffer, key, val string) {
	b.WriteString("\t<key>")
	_ = xml.EscapeText(b, []byte(key))
	b.WriteString("</key>\n\t<string>")
	_ = xml.EscapeText(b, []byte(val))
	b.WriteString("</string>\n")
}

// InstallService writes the macOS LaunchAgent plist and bootstraps it with launchctl.
func InstallService(ctx context.Context, opts InstallOptions) (string, error) {
	plistPath := ServiceFilePath()
	if plistPath == "" {
		return "", fmt.Errorf("cannot resolve macOS LaunchAgents path")
	}
	logPath := opts.LogPath
	if logPath == "" {
		logPath = DefaultLogPath()
	}
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		return "", fmt.Errorf("create LaunchAgents dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return "", fmt.Errorf("create daemon log dir: %w", err)
	}

	content, err := RenderLaunchAgentPlist(opts)
	if err != nil {
		return "", err
	}

	domain := fmt.Sprintf("gui/%d", os.Getuid())
	// Unload any previous instance cleanly before replacing the plist.
	_ = exec.CommandContext(ctx, "launchctl", "bootout", domain, plistPath).Run()
	_ = exec.CommandContext(ctx, "launchctl", "bootout", domain+"/"+ServiceLabel).Run()

	if err := os.WriteFile(plistPath, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write LaunchAgent plist: %w", err)
	}

	// Modern macOS (Monterey/Ventura/Sonoma/Sequoia/Tahoe) uses launchctl bootstrap.
	out, err := exec.CommandContext(ctx, "launchctl", "bootstrap", domain, plistPath).CombinedOutput()
	if err != nil {
		// Fallback for older setups or transient state where load succeeds.
		if loadOut, loadErr := exec.CommandContext(ctx, "launchctl", "load", "-w", plistPath).CombinedOutput(); loadErr != nil {
			return plistPath, fmt.Errorf("launchctl bootstrap failed (%v: %s); load fallback failed (%v: %s)",
				err, strings.TrimSpace(string(out)), loadErr, strings.TrimSpace(string(loadOut)))
		}
	}
	_ = exec.CommandContext(ctx, "launchctl", "kickstart", "-k", domain+"/"+ServiceLabel).Run()

	// Wait briefly for the socket to come online so immediate status calls show Running=true.
	time.Sleep(350 * time.Millisecond)
	return plistPath, nil
}

// UninstallService unloads the macOS LaunchAgent and removes its plist file.
func UninstallService(ctx context.Context) error {
	plistPath := ServiceFilePath()
	domain := "gui/" + strconv.Itoa(os.Getuid())
	if plistPath != "" {
		_ = exec.CommandContext(ctx, "launchctl", "bootout", domain, plistPath).Run()
		_ = exec.CommandContext(ctx, "launchctl", "bootout", domain+"/"+ServiceLabel).Run()
		if err := os.Remove(plistPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove LaunchAgent plist: %w", err)
		}
	}
	return nil
}
