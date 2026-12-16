package appservice

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/store/gdrive"
	"github.com/edynasty/bakguard/internal/store/onedrive"
	rclonestore "github.com/edynasty/bakguard/internal/store/rclone"
)

var authURLRegex = regexp.MustCompile(`https?://[^\s"'<>]+`)

func findBrewBinary() string {
	for _, p := range []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"} {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("brew"); err == nil && p != "" {
		return p
	}
	return ""
}

// InstallAuthEngine installs the rclone cloud OAuth engine via Homebrew on macOS
// so users can sign into Google Drive, OneDrive, and Dropbox with one click
// without registering custom GCP or Entra developer applications.
func (s *Service) InstallAuthEngine(ctx context.Context) (*CloudAdapterEnv, error) {
	if rclonestore.FindBinary() != "" {
		env := s.DetectCloudAdapters(ctx)
		return &env, nil
	}
	brewBin := findBrewBinary()
	if brewBin == "" {
		return nil, errors.New("Homebrew not found. Please install rclone (brew install rclone) or enter custom OAuth credentials under Advanced.")
	}

	installCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(installCtx, brewBin, "install", "rclone")
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 400 {
			msg = msg[len(msg)-400:]
		}
		return nil, fmt.Errorf("failed to install rclone via Homebrew: %w (%s)", err, msg)
	}
	env := s.DetectCloudAdapters(ctx)
	return &env, nil
}

// QuickCloudConnect runs a 1-click browser OAuth flow for Google Drive, OneDrive, or Dropbox.
// It uses native PKCE OAuth when built-in or custom OAuth credentials exist, and otherwise
// seamlessly delegates browser OAuth + automatic localhost callback to the rclone OAuth engine
// (auto-installing rclone via Homebrew when AutoInstallEngine is true).
func (s *Service) QuickCloudConnect(ctx context.Context, req QuickCloudConnectRequest) (*QuickCloudConnectResponse, error) {
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	switch provider {
	case "gdrive", "onedrive", "dropbox":
	default:
		return nil, fmt.Errorf("unsupported quick cloud provider %q (expected gdrive, onedrive, or dropbox)", req.Provider)
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = provider + "-cloud"
	}
	if strings.ContainsAny(name, "/\\\x00 \t") {
		return nil, fmt.Errorf("invalid connector name %q", name)
	}

	folder := strings.Trim(strings.TrimSpace(req.Folder), "/\\")
	if folder == "" {
		folder = "BakGuard"
	}

	customClientID := strings.TrimSpace(req.CustomClientID)
	customClientSecret := strings.TrimSpace(req.CustomClientSecret)

	// Path A: Native PKCE browser OAuth when built-in credentials or custom OAuth app are provided.
	if provider == "gdrive" && (customClientID != "" || gdrive.HasBuiltinCredentials()) {
		return s.quickConnectNativeOAuth(ctx, "gdrive", name, folder, customClientID, customClientSecret, req)
	}
	if provider == "onedrive" && (customClientID != "" || onedrive.HasBuiltinCredentials()) {
		return s.quickConnectNativeOAuth(ctx, "onedrive", name, folder, customClientID, customClientSecret, req)
	}

	// Path B: Zero-config 1-click browser OAuth via rclone (no GCP/Entra/Dropbox app registration needed).
	bin := rclonestore.FindBinary()
	if bin == "" && req.AutoInstallEngine {
		if _, err := s.InstallAuthEngine(ctx); err != nil {
			return nil, err
		}
		bin = rclonestore.FindBinary()
	}
	if bin == "" {
		return nil, errors.New("cloud OAuth helper (rclone) is not installed; click Install Helper or provide custom OAuth Client ID under Advanced")
	}

	rcloneRemoteName := sanitizeRcloneRemoteName("bakguard-" + name)
	rcloneBackend := provider
	extraArgs := []string{"config_is_local=true"}
	switch provider {
	case "gdrive":
		rcloneBackend = "drive"
		extraArgs = append(extraArgs, "scope=drive.file")
	case "onedrive":
		rcloneBackend = "onedrive"
		extraArgs = append(extraArgs, "config_type=onedrive")
	case "dropbox":
		rcloneBackend = "dropbox"
	}

	authCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()

	// Remove any stale partial config of the same generated name before creating.
	_ = exec.CommandContext(authCtx, bin, "config", "delete", rcloneRemoteName).Run()

	args := append([]string{"config", "create", rcloneRemoteName, rcloneBackend}, extraArgs...)
	cmd := exec.CommandContext(authCtx, bin, args...)
	// Feed empty lines in case a provider prompts for default selection confirmation.
	cmd.Stdin = strings.NewReader("\n\n\n")

	var combined bytes.Buffer
	pr, pw := io.Pipe()
	cmd.Stdout = io.MultiWriter(&combined, pw)
	cmd.Stderr = io.MultiWriter(&combined, pw)

	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		return nil, fmt.Errorf("launch browser authorization: %w", err)
	}

	emit := s.onAuthPrompt
	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		scanner := bufio.NewScanner(pr)
		sentURL := false
		for scanner.Scan() {
			line := scanner.Text()
			if !sentURL && emit != nil {
				if u := authURLRegex.FindString(line); u != "" && strings.Contains(u, "127.0.0.1") {
					sentURL = true
					emit(AuthPromptEvent{
						Remote:  name,
						Type:    provider,
						AuthURL: u,
					})
				}
			}
		}
	}()

	waitErr := cmd.Wait()
	_ = pw.Close()
	<-scanDone
	_ = pr.Close()

	if waitErr != nil {
		detail := strings.TrimSpace(combined.String())
		if len(detail) > 400 {
			detail = detail[len(detail)-400:]
		}
		return nil, fmt.Errorf("browser authorization failed: %w (%s)", waitErr, detail)
	}

	// Ensure the remote folder exists before initializing the encrypted CAS repository.
	_ = exec.CommandContext(ctx, bin, "mkdir", rcloneRemoteName+":"+folder).Run()

	saveResp, err := s.SaveConnector(ctx, ConnectorSaveRequest{
		Name:         name,
		Type:         "rclone",
		RcloneRemote: rcloneRemoteName,
		Path:         folder,
		Encrypt:      true,
		AutoSync:     !req.SetAsPrimary,
		InitRepo:     true,
	})
	if err != nil {
		return nil, err
	}

	primaryTarget := "local"
	if req.SetAsPrimary {
		ov, err := s.SetDefaultRouting(ctx, DefaultRoutingRequest{
			PrimaryTarget: name,
			KeepLocalCopy: req.KeepLocalCopy,
		})
		if err != nil {
			return nil, err
		}
		primaryTarget = ov.PrimaryTarget
	} else if cfg, _, cfgErr := s.loadConfigAndPaths(); cfgErr == nil {
		primaryTarget = cfg.EffectivePrimaryTarget()
	}

	return &QuickCloudConnectResponse{
		Connector:     saveResp.Connector,
		Method:        "rclone-oauth",
		Initialized:   saveResp.Initialized,
		PrimaryTarget: primaryTarget,
	}, nil
}

func (s *Service) quickConnectNativeOAuth(
	ctx context.Context,
	provider, name, folder, clientID, clientSecret string,
	req QuickCloudConnectRequest,
) (*QuickCloudConnectResponse, error) {
	saveReq := ConnectorSaveRequest{
		Name:         name,
		Type:         provider,
		Prefix:       folder,
		ClientID:     clientID,
		ClientSecret: clientSecret,
		Encrypt:      true,
		AutoSync:     !req.SetAsPrimary,
		InitRepo:     false,
	}
	if provider == "gdrive" {
		saveReq.Scope = "drive.file"
	} else if provider == "onedrive" {
		saveReq.AccountType = strings.TrimSpace(req.AccountType)
		if saveReq.AccountType == "" {
			saveReq.AccountType = onedrive.AccountPersonal
		}
		saveReq.TenantID = strings.TrimSpace(req.TenantID)
	}

	if _, err := s.SaveConnector(ctx, saveReq); err != nil {
		return nil, err
	}

	authCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	if _, err := s.AuthConnectorLogin(authCtx, name); err != nil {
		return nil, err
	}

	// Now initialize the encrypted CAS repo on the freshly authorized cloud drive.
	saveReq.OriginalName = name
	saveReq.InitRepo = true
	saveResp, err := s.SaveConnector(ctx, saveReq)
	if err != nil {
		return nil, err
	}

	primaryTarget := "local"
	if req.SetAsPrimary {
		ov, err := s.SetDefaultRouting(ctx, DefaultRoutingRequest{
			PrimaryTarget: name,
			KeepLocalCopy: req.KeepLocalCopy,
		})
		if err != nil {
			return nil, err
		}
		primaryTarget = ov.PrimaryTarget
	} else if cfg, _, cfgErr := s.loadConfigAndPaths(); cfgErr == nil {
		primaryTarget = cfg.EffectivePrimaryTarget()
	}

	return &QuickCloudConnectResponse{
		Connector:     saveResp.Connector,
		Method:        "native-oauth",
		Initialized:   saveResp.Initialized,
		PrimaryTarget: primaryTarget,
	}, nil
}

func sanitizeRcloneRemoteName(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "bakguard-cloud"
	}
	return out
}
