package localui_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/localui"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/store/local"
)

type testEnv struct {
	srv        *localui.Server
	token      string
	workDir    string
	remoteDir  string
	remoteRepo *cas.Repo
	eng        *snapshot.Engine
	cat        *catalog.Catalog
	cfg        *config.Config
	paths      config.Paths
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	root := t.TempDir()
	vaultDir := filepath.Join(root, "vault")
	remoteDir := filepath.Join(root, "remote-vault")
	workDir := filepath.Join(root, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatalf("mkdir work: %v", err)
	}

	paths := config.Paths{
		ConfigFile:     filepath.Join(root, "config.yaml"),
		DataDir:        root,
		VaultDir:       vaultDir,
		CatalogDB:      filepath.Join(root, "catalog.db"),
		CredentialsDir: filepath.Join(root, "credentials"),
		HostIDFile:     filepath.Join(root, "host_id"),
	}
	cfg := config.Default(paths)
	cfg.Remotes = []config.RemoteConfig{
		{
			Name:    "nas-local",
			Type:    "local",
			Path:    remoteDir,
			Encrypt: false,
		},
	}

	st, err := local.New("local", "local", vaultDir)
	if err != nil {
		t.Fatalf("local store: %v", err)
	}
	repo, err := cas.InitRepo(context.Background(), st, cas.InitOptions{Encrypt: false})
	if err != nil {
		t.Fatalf("init repo: %v", err)
	}

	cat, err := catalog.Open(paths.CatalogDB)
	if err != nil {
		t.Fatalf("open catalog: %v", err)
	}
	t.Cleanup(func() { _ = cat.Close() })

	eng := &snapshot.Engine{
		Repo:        repo,
		Catalog:     cat,
		HostID:      "macbook-test",
		MaxFileSize: cfg.Defaults.MaxFileSize,
	}

	openRemote := func(ctx context.Context, r config.RemoteConfig, initIfMissing bool) (*cas.Repo, func(), error) {
		rst, err := local.New(r.Name, r.Type, r.Path)
		if err != nil {
			return nil, func() {}, err
		}
		rr, err := cas.OpenRepo(ctx, rst, nil)
		if err != nil && initIfMissing {
			rr, err = cas.InitRepo(ctx, rst, cas.InitOptions{Encrypt: false})
		}
		if err != nil {
			return nil, func() {}, err
		}
		return rr, func() {}, nil
	}

	srv, err := localui.New(localui.Options{
		ListenAddr:     "127.0.0.1:0",
		Token:          "bkg_ui_test_token_1234567890",
		Paths:          paths,
		Config:         cfg,
		LocalRepo:      repo,
		Catalog:        cat,
		Engine:         eng,
		OpenRemote:     openRemote,
		DefaultScanDir: workDir,
		Redact: func(s string) string {
			return strings.ReplaceAll(s, "SUPER_SECRET_VAL", "[REDACTED]")
		},
	})
	if err != nil {
		t.Fatalf("localui.New: %v", err)
	}

	return &testEnv{
		srv:       srv,
		token:     "bkg_ui_test_token_1234567890",
		workDir:   workDir,
		remoteDir: remoteDir,
		eng:       eng,
		cat:       cat,
		cfg:       cfg,
		paths:     paths,
	}
}

func (e *testEnv) do(t *testing.T, method, target string, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:8787"+target, &buf)
	req.Host = "127.0.0.1:8787"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if _, hasAuth := headers["Authorization"]; !hasAuth {
		req.Header.Set("Authorization", "Bearer "+e.token)
	}
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestLocalUIRejectsNonLoopbackListenAddr(t *testing.T) {
	env := newTestEnv(t)
	_, err := localui.New(localui.Options{
		ListenAddr: "0.0.0.0:8787",
		Paths:      env.paths,
		Config:     env.cfg,
		LocalRepo:  env.eng.Repo,
		Catalog:    env.cat,
		Engine:     env.eng,
	})
	if err == nil {
		t.Fatalf("expected error for non-loopback listen addr 0.0.0.0:8787")
	}
}

func TestLocalUISecurityGuardsAndAssets(t *testing.T) {
	env := newTestEnv(t)

	// 1. Serves static UI shell without auth, with strict CSP.
	rec := env.do(t, http.MethodGet, "/", nil, map[string]string{"Authorization": ""})
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", rec.Code)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("unexpected CSP: %q", csp)
	}
	if !strings.Contains(rec.Body.String(), `name="color-scheme"`) {
		t.Fatalf("expected color-scheme meta tag in index.html")
	}
	if !strings.Contains(rec.Body.String(), `data-lang="zh-CN"`) || !strings.Contains(rec.Body.String(), `id="theme-toggle-btn"`) {
		t.Fatalf("expected bilingual switcher and theme toggle in local UI index.html")
	}
	if strings.Contains(strings.ToLower(rec.Body.String()), "http://") || strings.Contains(strings.ToLower(rec.Body.String()), "https://") {
		t.Fatalf("local UI index.html must not contain external http(s) URLs")
	}

	favRec := env.do(t, http.MethodGet, "/favicon.ico", nil, map[string]string{"Authorization": ""})
	if favRec.Code != http.StatusOK || !strings.Contains(favRec.Header().Get("Content-Type"), "image/svg+xml") {
		t.Fatalf("GET /favicon.ico = %d (%q), want 200 image/svg+xml", favRec.Code, favRec.Header().Get("Content-Type"))
	}

	// 2. Rejects DNS-rebinding non-loopback Host header.
	req := httptest.NewRequest(http.MethodGet, "http://evil.example/api/local/overview", nil)
	req.Host = "evil.example"
	req.Header.Set("Authorization", "Bearer "+env.token)
	badHostRec := httptest.NewRecorder()
	env.srv.Handler().ServeHTTP(badHostRec, req)
	if badHostRec.Code != http.StatusForbidden {
		t.Fatalf("non-loopback Host = %d, want 403", badHostRec.Code)
	}

	// 3. Rejects unauthenticated API requests.
	unauth := env.do(t, http.MethodGet, "/api/local/overview", nil, map[string]string{"Authorization": ""})
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauth overview = %d, want 401", unauth.Code)
	}

	// 4. Rejects cross-origin POST requests.
	badOrigin := env.do(t, http.MethodPost, "/api/local/scan", map[string]any{"dir": env.workDir}, map[string]string{
		"Origin": "https://evil.example",
	})
	if badOrigin.Code != http.StatusForbidden {
		t.Fatalf("cross-origin POST = %d, want 403", badOrigin.Code)
	}
}

func TestLocalUISnapshotsDiffRestoreSyncAndScanAdopt(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// Create a working config file and save snapshot.
	confPath := filepath.Join(env.workDir, "nginx.conf")
	if err := os.WriteFile(confPath, []byte("worker_processes 2;\nlisten 8080;\n"), 0o644); err != nil {
		t.Fatalf("write conf: %v", err)
	}
	m, err := env.eng.Save(ctx, snapshot.SaveOptions{
		Path:           confPath,
		Reason:         "before worker tuning",
		Actor:          "agent:antigravity",
		Origin:         "agent",
		RetentionClass: cas.RetentionWorking,
		Tags:           []string{"nginx"},
	})
	if err != nil {
		t.Fatalf("save: %v", err)
	}

	// Modify file on disk so diff shows changes.
	if err := os.WriteFile(confPath, []byte("worker_processes 8;\nlisten 8080;\n"), 0o644); err != nil {
		t.Fatalf("modify conf: %v", err)
	}

	// 1. Overview
	ovRec := env.do(t, http.MethodGet, "/api/local/overview", nil, nil)
	if ovRec.Code != http.StatusOK {
		t.Fatalf("overview = %d: %s", ovRec.Code, ovRec.Body.String())
	}
	var ov struct {
		HostID       string        `json:"host_id"`
		RemotesCount int           `json:"remotes_count"`
		Stats        catalog.Stats `json:"stats"`
	}
	if err := json.Unmarshal(ovRec.Body.Bytes(), &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if ov.HostID != "macbook-test" || ov.Stats.SnapshotCount != 1 || ov.RemotesCount != 1 {
		t.Fatalf("unexpected overview: %+v", ov)
	}

	// 2. Search snapshots
	listRec := env.do(t, http.MethodGet, "/api/local/snapshots?q=worker", nil, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list = %d: %s", listRec.Code, listRec.Body.String())
	}
	var listResp struct {
		Snapshots []catalog.SnapshotSummary `json:"snapshots"`
		Count     int                       `json:"count"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if listResp.Count != 1 || listResp.Snapshots[0].SnapshotID != m.SnapshotID {
		t.Fatalf("unexpected snapshots list: %+v", listResp)
	}

	// 3. Snapshot detail
	detRec := env.do(t, http.MethodGet, "/api/local/snapshots/"+m.SnapshotID, nil, nil)
	if detRec.Code != http.StatusOK {
		t.Fatalf("detail = %d: %s", detRec.Code, detRec.Body.String())
	}

	// 4. Visual Diff vs disk
	diffRec := env.do(t, http.MethodGet, "/api/local/snapshots/"+m.SnapshotID+"/diff", nil, nil)
	if diffRec.Code != http.StatusOK {
		t.Fatalf("diff = %d: %s", diffRec.Code, diffRec.Body.String())
	}
	var diffRes snapshot.DiffResult
	if err := json.Unmarshal(diffRec.Body.Bytes(), &diffRes); err != nil {
		t.Fatalf("decode diff: %v", err)
	}
	if !diffRes.HasChanges || len(diffRes.Entries) != 1 || !strings.Contains(diffRes.Entries[0].UnifiedDiff, "-worker_processes 2;") {
		t.Fatalf("unexpected diff: %+v", diffRes)
	}

	// 5. Dry-run Restore -> does not modify disk
	dryRec := env.do(t, http.MethodPost, "/api/local/snapshots/"+m.SnapshotID+"/restore", map[string]any{
		"dry_run": true,
	}, nil)
	if dryRec.Code != http.StatusOK {
		t.Fatalf("dry-run restore = %d: %s", dryRec.Code, dryRec.Body.String())
	}
	afterDry, _ := os.ReadFile(confPath)
	if !strings.Contains(string(afterDry), "worker_processes 8;") {
		t.Fatalf("dry-run modified file on disk")
	}

	// 6. Execute Restore -> restores original bytes + creates safety snapshot
	restRec := env.do(t, http.MethodPost, "/api/local/snapshots/"+m.SnapshotID+"/restore", map[string]any{
		"dry_run": false,
	}, nil)
	if restRec.Code != http.StatusOK {
		t.Fatalf("restore = %d: %s", restRec.Code, restRec.Body.String())
	}
	var restRes snapshot.RestoreResult
	if err := json.Unmarshal(restRec.Body.Bytes(), &restRes); err != nil {
		t.Fatalf("decode restore: %v", err)
	}
	if restRes.SafetySnapshotID == "" {
		t.Fatalf("expected pre-restore safety snapshot ID")
	}
	afterRestore, _ := os.ReadFile(confPath)
	if string(afterRestore) != "worker_processes 2;\nlisten 8080;\n" {
		t.Fatalf("unexpected restored content: %q", string(afterRestore))
	}

	// 7. Remotes list (sanitized) & Sync push
	remRec := env.do(t, http.MethodGet, "/api/local/remotes", nil, nil)
	if remRec.Code != http.StatusOK {
		t.Fatalf("remotes = %d: %s", remRec.Code, remRec.Body.String())
	}
	syncRec := env.do(t, http.MethodPost, "/api/local/sync", map[string]any{
		"remote":    "nas-local",
		"direction": "push",
	}, nil)
	if syncRec.Code != http.StatusOK {
		t.Fatalf("sync push = %d: %s", syncRec.Code, syncRec.Body.String())
	}

	// 8. Scan & Adopt legacy .bak file
	legacyPath := filepath.Join(env.workDir, "nginx.conf.bak.20261216")
	if err := os.WriteFile(legacyPath, []byte("worker_processes 1;\n"), 0o644); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	scanRec := env.do(t, http.MethodPost, "/api/local/scan", map[string]any{"dir": env.workDir}, nil)
	if scanRec.Code != http.StatusOK {
		t.Fatalf("scan = %d: %s", scanRec.Code, scanRec.Body.String())
	}
	var scanResp struct {
		Count   int                  `json:"count"`
		Matches []snapshot.ScanMatch `json:"matches"`
	}
	if err := json.Unmarshal(scanRec.Body.Bytes(), &scanResp); err != nil {
		t.Fatalf("decode scan: %v", err)
	}
	if scanResp.Count != 1 || scanResp.Matches[0].Path != legacyPath {
		t.Fatalf("unexpected scan response: %+v", scanResp)
	}

	adoptRec := env.do(t, http.MethodPost, "/api/local/adopt", map[string]any{
		"paths":        []string{legacyPath},
		"reason":       "adopt from web workbench",
		"prune_source": true,
		"dry_run":      false,
	}, nil)
	if adoptRec.Code != http.StatusOK {
		t.Fatalf("adopt = %d: %s", adoptRec.Code, adoptRec.Body.String())
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("expected legacy file to be pruned after verified adopt")
	}
}

func TestLocalUISyncBlocksSensitivePlaintextWith409(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	envFile := filepath.Join(env.workDir, ".env")
	if err := os.WriteFile(envFile, []byte("API_KEY=sk-live-secret-token-1234567890\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	if _, err := env.eng.Save(ctx, snapshot.SaveOptions{
		Path:           envFile,
		Reason:         "env backup",
		RetentionClass: cas.RetentionWorking,
	}); err != nil {
		t.Fatalf("save .env: %v", err)
	}

	syncRec := env.do(t, http.MethodPost, "/api/local/sync", map[string]any{
		"remote":    "nas-local",
		"direction": "push",
	}, nil)
	if syncRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for sensitive plaintext push, got %d: %s", syncRec.Code, syncRec.Body.String())
	}
	if !strings.Contains(syncRec.Body.String(), "ERR_SENSITIVE_PLAINTEXT_BLOCKED") {
		t.Fatalf("expected ERR_SENSITIVE_PLAINTEXT_BLOCKED code, got: %s", syncRec.Body.String())
	}
}

func TestLocalUIAssetsContainNoInnerHTMLAndStartShutdownClean(t *testing.T) {
	env := newTestEnv(t)

	jsRec := env.do(t, http.MethodGet, "/assets/app.js", nil, map[string]string{"Authorization": ""})
	if jsRec.Code != http.StatusOK {
		t.Fatalf("GET /assets/app.js = %d, want 200", jsRec.Code)
	}
	jsText := jsRec.Body.String()
	for _, banned := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write"} {
		if strings.Contains(jsText, banned) {
			t.Fatalf("app.js must not use %q", banned)
		}
	}
	if !strings.Contains(jsText, `"zh-CN"`) || !strings.Contains(jsText, "Intl.DateTimeFormat") {
		t.Fatalf("app.js missing bilingual i18n support")
	}

	cssRec := env.do(t, http.MethodGet, "/assets/app.css", nil, map[string]string{"Authorization": ""})
	if cssRec.Code != http.StatusOK {
		t.Fatalf("GET /assets/app.css = %d, want 200", cssRec.Code)
	}

	running, err := env.srv.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		_ = running.Shutdown(context.Background())
		_ = running.Wait()
	})

	if !strings.HasPrefix(running.LaunchURL, "http://127.0.0.1:") || !strings.Contains(running.LaunchURL, "#token=") {
		t.Fatalf("unexpected LaunchURL: %q", running.LaunchURL)
	}

	req, err := http.NewRequest(http.MethodGet, running.BaseURL+"/api/local/overview", nil)
	if err != nil {
		t.Fatalf("new req: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET live overview: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("live overview = %d, want 200", resp.StatusCode)
	}

	if err := running.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := running.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
}
