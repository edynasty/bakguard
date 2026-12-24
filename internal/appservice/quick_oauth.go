package appservice

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/daemon"
	"github.com/edynasty/bakguard/internal/store/gdrive"
	"github.com/edynasty/bakguard/internal/store/onedrive"
	rclonestore "github.com/edynasty/bakguard/internal/store/rclone"
)

// rcloneAuthURLRegex strictly matches the interactive OAuth initiation URL
// (e.g. http://127.0.0.1:53682/auth?state=...) and NEVER matches the
// Redirect URL notice ("http://127.0.0.1:53682/"), which is rclone's callback
// endpoint and would immediately abort authorization with "No code returned".
var rcloneAuthURLRegex = regexp.MustCompile(`https?://(?:127\.0\.0\.1|localhost):\d+/auth\?[^\s"'<>]+`)

func extractRcloneAuthURL(line string) string {
	return rcloneAuthURLRegex.FindString(line)
}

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

// CancelQuickAuth cancels any in-flight browser OAuth authorization so the
// localhost callback port (e.g. 127.0.0.1:53682) is released immediately.
func (s *Service) CancelQuickAuth() bool {
	s.quickAuthMu.Lock()
	cancel := s.quickAuthCancel
	s.quickAuthCancel = nil
	s.quickAuthMu.Unlock()
	if cancel != nil {
		cancel()
		return true
	}
	return false
}

func (s *Service) beginQuickAuth(parent context.Context, timeout time.Duration) (context.Context, func()) {
	s.quickAuthMu.Lock()
	if s.quickAuthCancel != nil {
		s.quickAuthCancel()
		s.quickAuthCancel = nil
	}
	s.quickAuthGen++
	gen := s.quickAuthGen
	ctx, cancel := context.WithTimeout(parent, timeout)
	s.quickAuthCancel = cancel
	s.quickAuthMu.Unlock()

	cleanup := func() {
		cancel()
		s.quickAuthMu.Lock()
		if s.quickAuthGen == gen {
			s.quickAuthCancel = nil
		}
		s.quickAuthMu.Unlock()
	}
	return ctx, cleanup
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
// delegates browser OAuth to `rclone authorize --auth-no-open-browser` followed by
// non-interactive remote creation so exactly one browser tab opens on `/auth?state=...`.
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
	authArgs, rcloneBackend, createArgs := buildRcloneProviderPlan(provider)

	authCtx, finishAuth := s.beginQuickAuth(ctx, 4*time.Minute)
	defer finishAuth()

	// Phase 1: Run `rclone authorize <backend> [blob] --auth-no-open-browser` so
	// rclone NEVER races to open its own browser tab. BakGuard parses ONLY the
	// `/auth?state=...` URL and opens the browser exactly once.
	tokenJSON, err := s.runRcloneAuthorize(authCtx, bin, provider, name, authArgs)
	if err != nil {
		return nil, err
	}

	// Phase 2: Create the rclone remote non-interactively using the obtained token.
	// Remove any stale partial config of the same generated name first.
	setupCtx, setupCancel := context.WithTimeout(ctx, 45*time.Second)
	defer setupCancel()
	_ = exec.CommandContext(setupCtx, bin, "config", "delete", rcloneRemoteName).Run()

	succeeded := false
	defer func() {
		if !succeeded {
			cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cleanCancel()
			_ = exec.CommandContext(cleanCtx, bin, "config", "delete", rcloneRemoteName).Run()
		}
	}()

	allCreateArgs := append([]string{}, createArgs...)
	allCreateArgs = append(allCreateArgs, "config_is_local=false", "token="+tokenJSON)
	if err := createRcloneRemoteNonInteractive(setupCtx, bin, rcloneRemoteName, rcloneBackend, allCreateArgs); err != nil {
		return nil, err
	}

	// Ensure the remote folder exists before initializing the encrypted CAS repository.
	if out, mkErr := exec.CommandContext(setupCtx, bin, "mkdir", rcloneRemoteName+":"+folder).CombinedOutput(); mkErr != nil {
		return nil, fmt.Errorf("create cloud folder %q failed: %w (%s)", folder, mkErr, truncateTail(string(out), 300))
	}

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
	succeeded = true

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

	if paths, pErr := s.resolvePaths(); pErr == nil {
		daemon.NotifySyncAsync(paths, name)
	}

	return &QuickCloudConnectResponse{
		Connector:     saveResp.Connector,
		Method:        "rclone-oauth",
		Initialized:   saveResp.Initialized,
		PrimaryTarget: primaryTarget,
	}, nil
}

func buildRcloneProviderPlan(provider string) (authArgs []string, backend string, createArgs []string) {
	switch provider {
	case "gdrive":
		blobBytes, _ := json.Marshal(map[string]string{"scope": "drive.file"})
		blob := base64.RawURLEncoding.EncodeToString(blobBytes)
		return []string{"authorize", "drive", blob, "--auth-no-open-browser"},
			"drive",
			[]string{"scope=drive.file", "config_shared_client_id=true", "config_change_team_drive=false"}
	case "onedrive":
		return []string{"authorize", "onedrive", "--auth-no-open-browser"},
			"onedrive",
			[]string{"config_type=onedrive"}
	case "dropbox":
		return []string{"authorize", "dropbox", "--auth-no-open-browser"},
			"dropbox",
			nil
	default:
		return []string{"authorize", provider, "--auth-no-open-browser"}, provider, nil
	}
}

func (s *Service) runRcloneAuthorize(
	ctx context.Context,
	bin, provider, connectorName string,
	authArgs []string,
) (string, error) {
	cmd := exec.CommandContext(ctx, bin, authArgs...)

	var combined bytes.Buffer
	pr, pw := io.Pipe()
	cmd.Stdout = io.MultiWriter(&combined, pw)
	cmd.Stderr = io.MultiWriter(&combined, pw)

	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		return "", fmt.Errorf("launch browser authorization: %w", err)
	}

	emit := s.onAuthPrompt
	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		scanner := bufio.NewScanner(pr)
		scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)
		sentURL := false
		for scanner.Scan() {
			line := scanner.Text()
			if !sentURL && emit != nil {
				if u := extractRcloneAuthURL(line); u != "" {
					sentURL = true
					emit(AuthPromptEvent{
						Remote:  connectorName,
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
		if errors.Is(ctx.Err(), context.Canceled) {
			return "", errors.New("browser authorization cancelled")
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", errors.New("browser authorization timed out; please retry")
		}
		return "", fmt.Errorf("browser authorization failed: %w (%s)", waitErr, truncateTail(combined.String(), 400))
	}

	tok, err := extractRcloneAuthorizeToken(combined.String())
	if err != nil {
		return "", err
	}
	return tok, nil
}

func extractRcloneAuthorizeToken(output string) (string, error) {
	const startMarker = "--->"
	const endMarker = "<---End paste"

	if startIdx := strings.Index(output, startMarker); startIdx >= 0 {
		rest := output[startIdx+len(startMarker):]
		if endIdx := strings.Index(rest, endMarker); endIdx >= 0 {
			candidate := strings.TrimSpace(rest[:endIdx])
			if isValidOAuthTokenJSON(candidate) {
				return candidate, nil
			}
		}
	}

	// Fallback: scan lines for a compact OAuth token JSON object.
	scanner := bufio.NewScanner(strings.NewReader(output))
	scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "{") && strings.HasSuffix(line, "}") && isValidOAuthTokenJSON(line) {
			return line, nil
		}
	}

	return "", fmt.Errorf("browser authorization did not return an OAuth token (%s)", truncateTail(output, 300))
}

func isValidOAuthTokenJSON(raw string) bool {
	if !json.Valid([]byte(raw)) {
		return false
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return false
	}
	tok, _ := m["access_token"].(string)
	return strings.TrimSpace(tok) != ""
}

type rcloneConfigStateResponse struct {
	State  string `json:"State"`
	Error  string `json:"Error"`
	Option *struct {
		Name       string `json:"Name"`
		DefaultStr string `json:"DefaultStr"`
		Examples   []struct {
			Value string `json:"Value"`
			Help  string `json:"Help"`
		} `json:"Examples"`
	} `json:"Option"`
}

func createRcloneRemoteNonInteractive(
	ctx context.Context,
	bin, remoteName, backend string,
	extraArgs []string,
) error {
	args := append([]string{"config", "create", remoteName, backend}, extraArgs...)
	args = append(args, "--non-interactive")
	out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("create rclone remote %q failed: %w (%s)", remoteName, err, truncateTail(string(out), 400))
	}

	stateResp, parseErr := parseRcloneStateJSON(out)
	if parseErr != nil {
		// Some older rclone builds print plain text on success; verify the remote exists.
		if exec.CommandContext(ctx, bin, "config", "show", remoteName).Run() == nil {
			return nil
		}
		return fmt.Errorf("parse rclone config response: %w (%s)", parseErr, truncateTail(string(out), 300))
	}

	for step := 0; step < 8; step++ {
		if strings.TrimSpace(stateResp.Error) != "" {
			return fmt.Errorf("rclone config error at state %q: %s", stateResp.State, strings.TrimSpace(stateResp.Error))
		}
		if strings.TrimSpace(stateResp.State) == "" {
			return nil
		}
		answer := ""
		if stateResp.Option != nil {
			if stateResp.Option.DefaultStr != "" {
				answer = stateResp.Option.DefaultStr
			} else if len(stateResp.Option.Examples) > 0 {
				answer = stateResp.Option.Examples[0].Value
			}
		}
		contOut, contErr := exec.CommandContext(
			ctx,
			bin,
			"config", "update", remoteName,
			"--continue",
			"--state", stateResp.State,
			"--result", answer,
			"--non-interactive",
		).CombinedOutput()
		if contErr != nil {
			return fmt.Errorf("rclone config continue (%s) failed: %w (%s)", stateResp.State, contErr, truncateTail(string(contOut), 400))
		}
		stateResp, parseErr = parseRcloneStateJSON(contOut)
		if parseErr != nil {
			return fmt.Errorf("parse rclone continue response: %w (%s)", parseErr, truncateTail(string(contOut), 300))
		}
	}

	return fmt.Errorf("rclone config did not complete after 8 interactive states (last state: %q)", stateResp.State)
}

func parseRcloneStateJSON(raw []byte) (rcloneConfigStateResponse, error) {
	var resp rcloneConfigStateResponse
	trimmed := bytes.TrimSpace(raw)
	// rclone may emit NOTICE lines before the JSON object; extract from the first '{'.
	if idx := bytes.IndexByte(trimmed, '{'); idx >= 0 {
		trimmed = trimmed[idx:]
	}
	if err := json.Unmarshal(trimmed, &resp); err != nil {
		return resp, err
	}
	return resp, nil
}

func truncateTail(s string, maxLen int) string {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) <= maxLen {
		return trimmed
	}
	return trimmed[len(trimmed)-maxLen:]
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

	authCtx, finishAuth := s.beginQuickAuth(ctx, 4*time.Minute)
	defer finishAuth()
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

	if paths, pErr := s.resolvePaths(); pErr == nil {
		daemon.NotifySyncAsync(paths, name)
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
