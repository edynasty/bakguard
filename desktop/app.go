package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"

	"github.com/edynasty/bakguard/internal/agentkit"
	"github.com/edynasty/bakguard/internal/appservice"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/daemon"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/version"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// PlatformInfo tells the frontend about the host runtime environment.
type PlatformInfo struct {
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	WailsRuntime bool   `json:"wails_runtime"`
}

// App exposes BakGuard's Go application service and macOS native OS dialogs to Wails.
type App struct {
	ctx          context.Context
	wailsStarted bool
	svc          *appservice.Service
}

// NewApp creates a desktop App bound to the shared appservice.Service.
func NewApp(configPath string) *App {
	a := &App{
		ctx: context.Background(),
	}
	a.svc = appservice.New(appservice.Options{
		ConfigPath: configPath,
		OnAuthPrompt: func(ev appservice.AuthPromptEvent) {
			if !a.wailsStarted || a.ctx == nil {
				return
			}
			wailsruntime.EventsEmit(a.ctx, "auth:prompt", ev)
			if ev.AuthURL != "" {
				wailsruntime.BrowserOpenURL(a.ctx, ev.AuthURL)
			}
		},
	})
	return a
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.wailsStarted = true
}

func (a *App) callCtx() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

// GetPlatformInfo reports OS, architecture, and whether native Wails runtime is active.
func (a *App) GetPlatformInfo() PlatformInfo {
	return PlatformInfo{
		OS:           goruntime.GOOS,
		Arch:         goruntime.GOARCH,
		WailsRuntime: a.wailsStarted,
	}
}

// GetOverview returns vault health, storage stats, recent snapshots, connectors, and agent harnesses.
func (a *App) GetOverview() (*appservice.OverviewResponse, error) {
	return a.svc.GetOverview(a.callCtx())
}

// InitVault initializes a local BakGuard vault.
func (a *App) InitVault(req appservice.InitVaultRequest) (*appservice.OverviewResponse, error) {
	return a.svc.InitVault(a.callCtx(), req)
}

// UpdateDefaults updates default retention class, max file size, and auto-sync remotes.
func (a *App) UpdateDefaults(req appservice.UpdateDefaultsRequest) (*appservice.OverviewResponse, error) {
	return a.svc.UpdateDefaults(a.callCtx(), req)
}

// CheckPath evaluates BakGuard's deterministic engineering policy gate for a target path.
func (a *App) CheckPath(path string) (*appservice.CheckPathResponse, error) {
	return a.svc.CheckPath(a.callCtx(), path)
}

// SaveSnapshot creates a new snapshot and optionally syncs it to auto-sync connectors.
func (a *App) SaveSnapshot(req appservice.SaveSnapshotRequest) (*appservice.SaveSnapshotResponse, error) {
	return a.svc.SaveSnapshot(a.callCtx(), req)
}

// ListSnapshots queries the local SQLite FTS5 catalog.
func (a *App) ListSnapshots(req appservice.ListSnapshotsRequest) (*appservice.ListSnapshotsResponse, error) {
	return a.svc.ListSnapshots(a.callCtx(), req)
}

// GetSnapshot returns full manifest metadata for a snapshot ID.
func (a *App) GetSnapshot(id string) (*appservice.SnapshotDetailResponse, error) {
	return a.svc.GetSnapshot(a.callCtx(), id)
}

// DiffSnapshot compares a snapshot against disk contents.
func (a *App) DiffSnapshot(id, toPath string) (*snapshot.DiffResult, error) {
	return a.svc.DiffSnapshot(a.callCtx(), id, toPath)
}

// ListFileVersions lists all snapshot versions matching sourcePath, newest first.
func (a *App) ListFileVersions(sourcePath string) (*appservice.ListSnapshotsResponse, error) {
	return a.svc.ListFileVersions(a.callCtx(), sourcePath)
}

// DiffTwoSnapshots compares two snapshot versions directly.
func (a *App) DiffTwoSnapshots(baseID, targetID string) (*snapshot.DiffResult, error) {
	return a.svc.DiffTwoSnapshots(a.callCtx(), baseID, targetID)
}

// RestoreSnapshot previews or restores a snapshot with optional safety backup.
func (a *App) RestoreSnapshot(req appservice.RestoreSnapshotRequest) (*snapshot.RestoreResult, error) {
	return a.svc.RestoreSnapshot(a.callCtx(), req)
}

// DeleteSnapshot deletes a local snapshot manifest and catalog entry.
func (a *App) DeleteSnapshot(id string) error {
	return a.svc.DeleteSnapshot(a.callCtx(), id)
}

// DeleteSnapshotWithOptions deletes a snapshot locally and optionally from synced cloud/remote stores.
func (a *App) DeleteSnapshotWithOptions(req appservice.DeleteSnapshotRequest) (*appservice.DeleteSnapshotResponse, error) {
	return a.svc.DeleteSnapshotWithOptions(a.callCtx(), req)
}

// DeleteSnapshotsBatch deletes multiple snapshots locally and optionally from synced cloud/remote stores.
func (a *App) DeleteSnapshotsBatch(req appservice.DeleteSnapshotsBatchRequest) (*appservice.DeleteSnapshotsBatchResponse, error) {
	return a.svc.DeleteSnapshotsBatch(a.callCtx(), req)
}

// ListConnectorCatalog returns all 12 supported connector specifications.
func (a *App) ListConnectorCatalog() []appservice.ConnectorTypeSpec {
	return a.svc.ListConnectorCatalog()
}

// DetectCloudAdapters probes macOS iCloud CloudDocs and installed rclone remotes.
func (a *App) DetectCloudAdapters() appservice.CloudAdapterEnv {
	return a.svc.DetectCloudAdapters(a.callCtx())
}

// ListConnectors returns configured sanitized connectors with OAuth status.
func (a *App) ListConnectors() ([]appservice.ConnectorView, error) {
	return a.svc.ListConnectors(a.callCtx())
}

// SaveConnector creates or updates a storage connector, storing inline secrets in 0600 files.
func (a *App) SaveConnector(req appservice.ConnectorSaveRequest) (*appservice.ConnectorSaveResponse, error) {
	return a.svc.SaveConnector(a.callCtx(), req)
}

// TestConnector tests live connectivity, latency, and repository initialization state.
func (a *App) TestConnector(req appservice.ConnectorTestRequest) (*appservice.ConnectorTestResponse, error) {
	return a.svc.TestConnector(a.callCtx(), req)
}

// DeleteConnector removes a connector from config.yaml without touching remote data.
func (a *App) DeleteConnector(name string) error {
	return a.svc.DeleteConnector(a.callCtx(), name)
}

// SyncConnector runs additive push or pull against one or all connectors.
func (a *App) SyncConnector(req appservice.SyncRequest) (*appservice.SyncResponse, error) {
	return a.svc.SyncConnector(a.callCtx(), req)
}

// SetConnectorAutoSync toggles whether a storage location receives automatic Agent backups.
func (a *App) SetConnectorAutoSync(name string, enabled bool) ([]string, error) {
	return a.svc.SetConnectorAutoSync(a.callCtx(), name, enabled)
}

// RelocateLocalVault moves the local Agent backup repository to a new path and updates config.yaml.
func (a *App) RelocateLocalVault(req appservice.RelocateVaultRequest) (*appservice.RelocateVaultResponse, error) {
	return a.svc.RelocateLocalVault(a.callCtx(), req)
}

// MigrateLocation transfers Agent snapshots between any two managed locations and optionally updates routing.
func (a *App) MigrateLocation(req appservice.MigrateLocationRequest) (*appservice.MigrateLocationResponse, error) {
	return a.svc.MigrateLocation(a.callCtx(), req)
}

// SetDefaultRouting configures where Agent backups land by default and whether local blobs are kept.
func (a *App) SetDefaultRouting(req appservice.DefaultRoutingRequest) (*appservice.OverviewResponse, error) {
	return a.svc.SetDefaultRouting(a.callCtx(), req)
}

// SaveRoutingRule adds or updates a custom Agent backup routing rule.
func (a *App) SaveRoutingRule(rule config.RoutingRule) ([]config.RoutingRule, error) {
	return a.svc.SaveRoutingRule(a.callCtx(), rule)
}

// DeleteRoutingRule removes a custom routing rule by ID.
func (a *App) DeleteRoutingRule(id string) ([]config.RoutingRule, error) {
	return a.svc.DeleteRoutingRule(a.callCtx(), id)
}

// EvaluateRoute simulates which routing rule and landing target match a candidate path.
func (a *App) EvaluateRoute(req appservice.EvaluateRouteRequest) (config.RouteDecision, error) {
	return a.svc.EvaluateRoute(a.callCtx(), req)
}

// ListLocationQuotas probes storage capacity across local and all registered remote/cloud locations.
func (a *App) ListLocationQuotas() ([]appservice.LocationQuota, error) {
	return a.svc.ListLocationQuotas(a.callCtx())
}

// GetLocationQuota probes storage capacity for a single named location ("local" or connector name).
func (a *App) GetLocationQuota(name string) (appservice.LocationQuota, error) {
	return a.svc.GetLocationQuota(a.callCtx(), name)
}

// QuickCloudConnect runs 1-click browser OAuth for Google Drive, OneDrive, or Dropbox.
func (a *App) QuickCloudConnect(req appservice.QuickCloudConnectRequest) (*appservice.QuickCloudConnectResponse, error) {
	return a.svc.QuickCloudConnect(a.callCtx(), req)
}

// CancelQuickAuth cancels an in-flight browser OAuth flow and releases the localhost callback port.
func (a *App) CancelQuickAuth() bool {
	return a.svc.CancelQuickAuth()
}

// InstallAuthEngine installs the cloud OAuth helper (rclone) via Homebrew on macOS.
func (a *App) InstallAuthEngine() (*appservice.CloudAdapterEnv, error) {
	return a.svc.InstallAuthEngine(a.callCtx())
}

// AuthConnectorLogin starts OAuth2 login for a Google Drive or OneDrive connector.
func (a *App) AuthConnectorLogin(name string) (*appservice.ConnectorAuthStatus, error) {
	return a.svc.AuthConnectorLogin(a.callCtx(), name)
}

// AuthConnectorLogout removes the stored OAuth2 token for a connector.
func (a *App) AuthConnectorLogout(name string) (*appservice.ConnectorAuthStatus, error) {
	return a.svc.AuthConnectorLogout(a.callCtx(), name)
}

// ScanLegacy scans a directory for scattered legacy backup files.
func (a *App) ScanLegacy(dir string) (*appservice.ScanResponse, error) {
	return a.svc.ScanLegacy(a.callCtx(), dir)
}

// AdoptLegacy ingests selected legacy backup files into the CAS vault.
func (a *App) AdoptLegacy(req appservice.AdoptRequest) (*snapshot.AdoptResult, error) {
	return a.svc.AdoptLegacy(a.callCtx(), req)
}

// GetAgentStatus reports AI agent rules/skills/hooks installation status.
func (a *App) GetAgentStatus() (*agentkit.StatusResult, error) {
	return a.svc.GetAgentStatus()
}

// InstallAgentAssets installs or updates rules, skill, and optional hook for an AI harness.
func (a *App) InstallAgentAssets(req appservice.InstallAgentRequest) (*agentkit.InstallResult, error) {
	return a.svc.InstallAgentAssets(req)
}

// UninstallAgentAssets removes BakGuard rules, skill, and optional hook for an AI harness.
func (a *App) UninstallAgentAssets(req appservice.UninstallAgentRequest) (*agentkit.InstallResult, error) {
	return a.svc.UninstallAgentAssets(req)
}

// ToggleAgentComponent installs or uninstalls a single asset ("rule", "skill", or "hook") for one harness.
func (a *App) ToggleAgentComponent(req appservice.ToggleAgentComponentRequest) (*agentkit.HarnessResult, error) {
	return a.svc.ToggleAgentComponent(req)
}

// GetDaemonStatus reports OS login service registration and live background sync daemon status.
func (a *App) GetDaemonStatus() (*daemon.Status, error) {
	return a.svc.GetDaemonStatus(a.callCtx())
}

// SetDaemonEnabled installs/starts or stops/uninstalls the background sync daemon.
func (a *App) SetDaemonEnabled(req appservice.SetDaemonEnabledRequest) (*daemon.Status, error) {
	return a.svc.SetDaemonEnabled(a.callCtx(), req)
}

// UpdateDaemonConfig updates daemon sync interval / pull_index settings and reloads the live daemon.
func (a *App) UpdateDaemonConfig(req appservice.UpdateDaemonConfigRequest) (*daemon.Status, error) {
	return a.svc.UpdateDaemonConfig(a.callCtx(), req)
}

// TriggerDaemonSync asks the background daemon to start an immediate sync pass.
func (a *App) TriggerDaemonSync(remote string) (*daemon.Status, error) {
	return a.svc.TriggerDaemonSync(a.callCtx(), remote, false)
}

// GetDaemonLogs returns recent lines from the background sync daemon log file.
func (a *App) GetDaemonLogs(lines int) (*appservice.DaemonLogsResponse, error) {
	return a.svc.GetDaemonLogs(lines)
}

// GetNetworkProxy returns the configured proxy policy and auto-detected OS proxy settings.
func (a *App) GetNetworkProxy() (*daemon.ProxyStatusInfo, error) {
	return a.svc.GetNetworkProxy(a.callCtx())
}

// UpdateNetworkProxy validates, saves, and hot-applies proxy settings across app and daemon.
func (a *App) UpdateNetworkProxy(req config.ProxyConfig) (*daemon.ProxyStatusInfo, error) {
	return a.svc.UpdateNetworkProxy(a.callCtx(), req)
}

// TestNetworkProxy tests reachability and latency through the candidate proxy configuration.
func (a *App) TestNetworkProxy(req config.ProxyConfig) (*daemon.ProxyTestResult, error) {
	return a.svc.TestNetworkProxy(a.callCtx(), req)
}

// GetVersionInfo returns build and semantic version metadata for BakGuard.
func (a *App) GetVersionInfo() version.Info {
	return a.svc.GetVersionInfo()
}

// CheckForUpdates checks GitHub Releases for a newer version of BakGuard.
func (a *App) CheckForUpdates() (*appservice.UpdateCheckResponse, error) {
	return a.svc.CheckForUpdates(a.callCtx())
}

// PickFile opens a native OS file picker dialog and returns the selected path.
func (a *App) PickFile(title string) (string, error) {
	if !a.wailsStarted {
		return "", errors.New("native file dialog is only available inside BakGuard.app")
	}
	if strings.TrimSpace(title) == "" {
		title = "Choose File"
	}
	return wailsruntime.OpenFileDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title:                      title,
		ShowHiddenFiles:            true,
		CanCreateDirectories:       false,
		TreatPackagesAsDirectories: false,
	})
}

// PickDirectory opens a native OS folder picker dialog and returns the selected directory path.
func (a *App) PickDirectory(title string) (string, error) {
	if !a.wailsStarted {
		return "", errors.New("native folder dialog is only available inside BakGuard.app")
	}
	if strings.TrimSpace(title) == "" {
		title = "Choose Folder"
	}
	return wailsruntime.OpenDirectoryDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title:                title,
		ShowHiddenFiles:      true,
		CanCreateDirectories: true,
	})
}

// RevealInFinder reveals a file or opens a folder in Finder (macOS) or file manager.
func (a *App) RevealInFinder(rawPath string) error {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return errors.New("path is required")
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[2:])
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return err
	}
	info, statErr := os.Stat(abs)
	target := abs
	if statErr != nil {
		// Fall back to existing parent directory if file was removed on disk.
		parent := filepath.Dir(abs)
		if _, pErr := os.Stat(parent); pErr != nil {
			return fmt.Errorf("path does not exist: %s", abs)
		}
		target = parent
		info, _ = os.Stat(target)
	}

	switch goruntime.GOOS {
	case "darwin":
		if info != nil && info.IsDir() {
			return exec.Command("open", target).Start()
		}
		return exec.Command("open", "-R", target).Start()
	case "linux":
		dir := target
		if info != nil && !info.IsDir() {
			dir = filepath.Dir(target)
		}
		return exec.Command("xdg-open", dir).Start()
	default:
		return fmt.Errorf("reveal in file manager unsupported on %s", goruntime.GOOS)
	}
}

// OpenExternalURL opens an http(s) URL in the system default browser.
func (a *App) OpenExternalURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("only http and https URLs are permitted")
	}
	if a.wailsStarted && a.ctx != nil {
		wailsruntime.BrowserOpenURL(a.ctx, u.String())
		return nil
	}
	if goruntime.GOOS == "darwin" {
		return exec.Command("open", u.String()).Start()
	}
	return nil
}

// ToggleMaximize toggles window zoom/maximize (standard macOS titlebar double-click behavior).
func (a *App) ToggleMaximize() {
	if a.wailsStarted && a.ctx != nil {
		wailsruntime.WindowToggleMaximise(a.ctx)
	}
}

// SetAppIconTheme switches the live macOS Dock icon between light and dark variants.
func (a *App) SetAppIconTheme(dark bool) {
	if !a.wailsStarted {
		return
	}
	if dark {
		setPlatformDockIcon(appIconDark)
	} else {
		setPlatformDockIcon(appIcon)
	}
}
