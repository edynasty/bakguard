package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"

	"github.com/edynasty/bakguard/internal/appservice"
	"github.com/edynasty/bakguard/internal/config"
)

func runPreviewHTTP(addr string, app *App, embeddedAssets embed.FS) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid preview-http address %q: %w", addr, err)
	}
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return fmt.Errorf("preview-http must bind to loopback only (got %q)", host)
	}

	subFS, err := fs.Sub(embeddedAssets, "frontend/dist")
	if err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/__preview_api/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSONErr(w, http.StatusMethodNotAllowed, "POST required")
			return
		}
		method := strings.TrimPrefix(r.URL.Path, "/__preview_api/")
		body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			writeJSONErr(w, http.StatusBadRequest, err.Error())
			return
		}
		res, callErr := dispatchPreviewMethod(app, method, body)
		if callErr != nil {
			writeJSONErr(w, http.StatusBadRequest, callErr.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": res})
	})

	fileServer := http.FileServer(http.FS(subFS))
	mux.Handle("/", fileServer)

	fmt.Printf("BakGuard preview HTTP listening at http://%s\n", addr)
	return http.ListenAndServe(addr, mux)
}

func dispatchPreviewMethod(app *App, method string, body []byte) (any, error) {
	switch method {
	case "GetPlatformInfo":
		return app.GetPlatformInfo(), nil
	case "GetOverview":
		return app.GetOverview()
	case "InitVault":
		var req appservice.InitVaultRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.InitVault(req)
	case "UpdateDefaults":
		var req appservice.UpdateDefaultsRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.UpdateDefaults(req)
	case "CheckPath":
		var req struct {
			Path string `json:"path"`
		}
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.CheckPath(req.Path)
	case "SaveSnapshot":
		var req appservice.SaveSnapshotRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.SaveSnapshot(req)
	case "ListSnapshots":
		var req appservice.ListSnapshotsRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.ListSnapshots(req)
	case "GetSnapshot":
		var req struct {
			ID string `json:"id"`
		}
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.GetSnapshot(req.ID)
	case "DiffSnapshot":
		var req struct {
			ID     string `json:"id"`
			ToPath string `json:"to_path"`
		}
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.DiffSnapshot(req.ID, req.ToPath)
	case "ListFileVersions":
		var req struct {
			SourcePath string `json:"source_path"`
		}
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.ListFileVersions(req.SourcePath)
	case "DiffTwoSnapshots":
		var req struct {
			BaseID   string `json:"base_id"`
			TargetID string `json:"target_id"`
		}
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.DiffTwoSnapshots(req.BaseID, req.TargetID)
	case "RestoreSnapshot":
		var req appservice.RestoreSnapshotRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.RestoreSnapshot(req)
	case "DeleteSnapshot":
		var req struct {
			ID string `json:"id"`
		}
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, app.DeleteSnapshot(req.ID)
	case "DeleteSnapshotWithOptions":
		var req appservice.DeleteSnapshotRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.DeleteSnapshotWithOptions(req)
	case "DeleteSnapshotsBatch":
		var req appservice.DeleteSnapshotsBatchRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.DeleteSnapshotsBatch(req)
	case "ListConnectorCatalog":
		return app.ListConnectorCatalog(), nil
	case "DetectCloudAdapters":
		return app.DetectCloudAdapters(), nil
	case "ListConnectors":
		return app.ListConnectors()
	case "SaveConnector":
		var req appservice.ConnectorSaveRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.SaveConnector(req)
	case "TestConnector":
		var req appservice.ConnectorTestRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.TestConnector(req)
	case "DeleteConnector":
		var req struct {
			Name string `json:"name"`
		}
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, app.DeleteConnector(req.Name)
	case "SyncConnector":
		var req appservice.SyncRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.SyncConnector(req)
	case "SetConnectorAutoSync":
		var req struct {
			Name    string `json:"name"`
			Enabled bool   `json:"enabled"`
		}
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.SetConnectorAutoSync(req.Name, req.Enabled)
	case "RelocateLocalVault":
		var req appservice.RelocateVaultRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.RelocateLocalVault(req)
	case "MigrateLocation":
		var req appservice.MigrateLocationRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.MigrateLocation(req)
	case "SetDefaultRouting":
		var req appservice.DefaultRoutingRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.SetDefaultRouting(req)
	case "SaveRoutingRule":
		var req config.RoutingRule
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.SaveRoutingRule(req)
	case "DeleteRoutingRule":
		var req struct {
			ID string `json:"id"`
		}
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.DeleteRoutingRule(req.ID)
	case "EvaluateRoute":
		var req appservice.EvaluateRouteRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.EvaluateRoute(req)
	case "ListLocationQuotas":
		return app.ListLocationQuotas()
	case "GetLocationQuota":
		var req struct {
			Name string `json:"name"`
		}
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.GetLocationQuota(req.Name)
	case "QuickCloudConnect":
		var req appservice.QuickCloudConnectRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.QuickCloudConnect(req)
	case "CancelQuickAuth":
		return app.CancelQuickAuth(), nil
	case "InstallAuthEngine":
		return app.InstallAuthEngine()
	case "AuthConnectorLogin":
		var req struct {
			Name string `json:"name"`
		}
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.AuthConnectorLogin(req.Name)
	case "AuthConnectorLogout":
		var req struct {
			Name string `json:"name"`
		}
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.AuthConnectorLogout(req.Name)
	case "ScanLegacy":
		var req struct {
			Dir string `json:"dir"`
		}
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.ScanLegacy(req.Dir)
	case "AdoptLegacy":
		var req appservice.AdoptRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.AdoptLegacy(req)
	case "GetAgentStatus":
		return app.GetAgentStatus()
	case "InstallAgentAssets":
		var req appservice.InstallAgentRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.InstallAgentAssets(req)
	case "UninstallAgentAssets":
		var req appservice.UninstallAgentRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.UninstallAgentAssets(req)
	case "ToggleAgentComponent":
		var req appservice.ToggleAgentComponentRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.ToggleAgentComponent(req)
	case "GetDaemonStatus":
		return app.GetDaemonStatus()
	case "SetDaemonEnabled":
		var req appservice.SetDaemonEnabledRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.SetDaemonEnabled(req)
	case "UpdateDaemonConfig":
		var req appservice.UpdateDaemonConfigRequest
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.UpdateDaemonConfig(req)
	case "TriggerDaemonSync":
		var req struct {
			Remote string `json:"remote"`
		}
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.TriggerDaemonSync(req.Remote)
	case "GetDaemonLogs":
		var req struct {
			Lines int `json:"lines"`
		}
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.GetDaemonLogs(req.Lines)
	case "GetNetworkProxy":
		return app.GetNetworkProxy()
	case "UpdateNetworkProxy":
		var req config.ProxyConfig
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.UpdateNetworkProxy(req)
	case "TestNetworkProxy":
		var req config.ProxyConfig
		if err := unmarshalOpt(body, &req); err != nil {
			return nil, err
		}
		return app.TestNetworkProxy(req)
	case "GetVersionInfo":
		return app.GetVersionInfo(), nil
	case "CheckForUpdates":
		return app.CheckForUpdates()
	case "SetAppIconTheme":
		return map[string]bool{"ok": true}, nil
	default:
		return nil, fmt.Errorf("unknown preview api method %q", method)
	}
}

func unmarshalOpt(body []byte, dst any) error {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" || trimmed == "{}" {
		return nil
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return errors.New("invalid JSON payload: " + err.Error())
	}
	return nil
}

func writeJSONErr(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
