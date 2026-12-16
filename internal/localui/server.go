package localui

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/localui/assets"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/syncer"
)

const (
	defaultListenAddr = "127.0.0.1:0"
	maxJSONBodyBytes  = 1 << 20 // 1 MiB
	defaultListLimit  = 100
	maxListLimit      = 500
	localUICSP        = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"
)

// RemoteOpener opens (and optionally initializes) a registered remote CAS repository.
type RemoteOpener func(ctx context.Context, r config.RemoteConfig, initIfMissing bool) (*cas.Repo, func(), error)

// Options configures a loopback-only local BakGuard Workbench server.
type Options struct {
	ListenAddr     string
	Token          string
	Paths          config.Paths
	Config         *config.Config
	LocalRepo      *cas.Repo
	Catalog        *catalog.Catalog
	Engine         *snapshot.Engine
	OpenRemote     RemoteOpener
	Redact         func(string) string
	DefaultScanDir string
}

// Server serves the embedded local BakGuard Web Workbench over loopback HTTP.
type Server struct {
	listenAddr     string
	token          string
	tokenHash      [32]byte
	paths          config.Paths
	cfg            *config.Config
	localRepo      *cas.Repo
	catalog        *catalog.Catalog
	engine         *snapshot.Engine
	openRemote     RemoteOpener
	redactFn       func(string) string
	defaultScanDir string

	mu        sync.RWMutex
	boundPort string
	opMu      sync.Mutex
	mux       *http.ServeMux
	handler   http.Handler
}

// New constructs a loopback-only local UI server and validates its configuration.
func New(opts Options) (*Server, error) {
	if opts.Config == nil {
		return nil, errors.New("localui: nil config")
	}
	if opts.LocalRepo == nil {
		return nil, errors.New("localui: nil local repo")
	}
	if opts.Catalog == nil {
		return nil, errors.New("localui: nil catalog")
	}
	if opts.Engine == nil {
		return nil, errors.New("localui: nil snapshot engine")
	}

	addr := strings.TrimSpace(opts.ListenAddr)
	if addr == "" {
		addr = defaultListenAddr
	}
	if err := validateLoopbackListenAddr(addr); err != nil {
		return nil, err
	}

	tok := strings.TrimSpace(opts.Token)
	if tok == "" {
		var raw [24]byte
		if _, err := io.ReadFull(rand.Reader, raw[:]); err != nil {
			return nil, fmt.Errorf("localui: generate session token: %w", err)
		}
		tok = "bkg_ui_" + hex.EncodeToString(raw[:])
	}

	defaultDir := strings.TrimSpace(opts.DefaultScanDir)
	if defaultDir == "" {
		if wd, err := os.Getwd(); err == nil {
			defaultDir = wd
		}
	}

	s := &Server{
		listenAddr:     addr,
		token:          tok,
		tokenHash:      sha256.Sum256([]byte(tok)),
		paths:          opts.Paths,
		cfg:            opts.Config,
		localRepo:      opts.LocalRepo,
		catalog:        opts.Catalog,
		engine:         opts.Engine,
		openRemote:     opts.OpenRemote,
		redactFn:       opts.Redact,
		defaultScanDir: defaultDir,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("GET /favicon.ico", s.handleFavicon)
	mux.HandleFunc("GET /assets/app.css", s.handleCSS)
	mux.HandleFunc("GET /assets/app.js", s.handleJS)

	mux.HandleFunc("GET /api/local/overview", s.withAuth(s.handleOverview))
	mux.HandleFunc("GET /api/local/snapshots", s.withAuth(s.handleListSnapshots))
	mux.HandleFunc("GET /api/local/snapshots/{id}", s.withAuth(s.handleGetSnapshot))
	mux.HandleFunc("GET /api/local/snapshots/{id}/diff", s.withAuth(s.handleDiffSnapshot))
	mux.HandleFunc("POST /api/local/snapshots/{id}/restore", s.withAuth(s.handleRestoreSnapshot))
	mux.HandleFunc("GET /api/local/remotes", s.withAuth(s.handleListRemotes))
	mux.HandleFunc("POST /api/local/sync", s.withAuth(s.handleSync))
	mux.HandleFunc("POST /api/local/scan", s.withAuth(s.handleScan))
	mux.HandleFunc("POST /api/local/adopt", s.withAuth(s.handleAdopt))

	s.mux = mux
	s.handler = s.withSecurityHeaders(s.withLoopbackGuard(mux))
	return s, nil
}

// Token returns the ephemeral per-session bearer token for this server.
func (s *Server) Token() string {
	return s.token
}

// Handler returns the configured HTTP handler with all loopback, CSP, and auth guards.
func (s *Server) Handler() http.Handler {
	return s.handler
}

// RunningServer represents an active loopback HTTP listener serving the local UI.
type RunningServer struct {
	BoundAddr string
	LaunchURL string
	BaseURL   string
	httpSrv   *http.Server
	serveErr  <-chan error
	waitOnce  sync.Once
	waitErr   error
}

// Wait blocks until the server exits and returns any non-graceful error.
// It is safe to call multiple times.
func (r *RunningServer) Wait() error {
	r.waitOnce.Do(func() {
		err := <-r.serveErr
		if !errors.Is(err, http.ErrServerClosed) {
			r.waitErr = err
		}
	})
	return r.waitErr
}

// Shutdown gracefully stops the HTTP server, force-closing if ctx expires.
func (r *RunningServer) Shutdown(ctx context.Context) error {
	err := r.httpSrv.Shutdown(ctx)
	if err != nil {
		_ = r.httpSrv.Close()
	}
	return err
}

// Start binds the configured loopback address and begins serving in a background goroutine.
func (s *Server) Start() (*RunningServer, error) {
	ln, err := net.Listen("tcp", s.listenAddr)
	if err != nil {
		return nil, fmt.Errorf("localui: listen %q: %w", s.listenAddr, err)
	}

	boundAddr := ln.Addr().String()
	host, port, err := net.SplitHostPort(boundAddr)
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("localui: parse bound address %q: %w", boundAddr, err)
	}

	s.mu.Lock()
	s.boundPort = port
	s.mu.Unlock()

	displayHost := host
	if strings.Contains(displayHost, ":") {
		displayHost = "[" + displayHost + "]"
	}
	baseURL := fmt.Sprintf("http://%s:%s", displayHost, port)
	launchURL := fmt.Sprintf("%s/#token=%s", baseURL, url.QueryEscape(s.token))

	httpSrv := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- httpSrv.Serve(ln)
	}()

	return &RunningServer{
		BoundAddr: boundAddr,
		BaseURL:   baseURL,
		LaunchURL: launchURL,
		httpSrv:   httpSrv,
		serveErr:  errCh,
	}, nil
}

func validateLoopbackListenAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("localui: invalid listen address %q (expected host:port): %w", addr, err)
	}
	if strings.TrimSpace(host) == "" {
		return fmt.Errorf("localui: listen address %q must bind explicitly to loopback (127.0.0.1, ::1, or localhost)", addr)
	}
	if !isLoopbackHost(host) {
		return fmt.Errorf("localui: non-loopback listen host %q is forbidden; use 127.0.0.1, ::1, or localhost", host)
	}
	if port != "0" {
		p, err := strconv.Atoi(port)
		if err != nil || p < 0 || p > 65535 {
			return fmt.Errorf("localui: invalid port in listen address %q", addr)
		}
	}
	return nil
}

func isLoopbackHost(host string) bool {
	h := strings.TrimSpace(strings.Trim(host, "[]"))
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) currentBoundPort() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.boundPort
}

func (s *Server) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", localUICSP)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withLoopbackGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, port := splitHostOptionalPort(r.Host)
		if !isLoopbackHost(host) {
			s.writeError(w, http.StatusForbidden, "FORBIDDEN_HOST", "non-loopback Host header rejected")
			return
		}
		if bp := s.currentBoundPort(); bp != "" && port != "" && port != bp {
			s.writeError(w, http.StatusForbidden, "FORBIDDEN_HOST", "mismatched Host port rejected")
			return
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" && sfs != "same-origin" && sfs != "none" {
				s.writeError(w, http.StatusForbidden, "FORBIDDEN_ORIGIN", "cross-site request blocked")
				return
			}
			if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
				if !s.isAllowedOrigin(origin) {
					s.writeError(w, http.StatusForbidden, "FORBIDDEN_ORIGIN", "non-loopback Origin header rejected")
					return
				}
			}
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) isAllowedOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if !isLoopbackHost(u.Hostname()) {
		return false
	}
	if bp := s.currentBoundPort(); bp != "" && u.Port() != bp {
		return false
	}
	return true
}

func splitHostOptionalPort(hostport string) (string, string) {
	hp := strings.TrimSpace(hostport)
	if hp == "" {
		return "", ""
	}
	if h, p, err := net.SplitHostPort(hp); err == nil {
		return h, p
	}
	return strings.Trim(hp, "[]"), ""
}

func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		authz := strings.TrimSpace(r.Header.Get("Authorization"))
		if len(authz) < 8 || !strings.EqualFold(authz[:7], "Bearer ") {
			w.Header().Set("WWW-Authenticate", `Bearer realm="bakguard-local-ui"`)
			s.writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "missing or invalid bearer token")
			return
		}
		got := sha256.Sum256([]byte(strings.TrimSpace(authz[7:])))
		if subtle.ConstantTimeCompare(got[:], s.tokenHash[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="bakguard-local-ui"`)
			s.writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid session token")
			return
		}
		next(w, r)
	}
}

func (s *Server) handleIndex(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(assets.IndexHTML)
}

const faviconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#1455b0"/><path d="M16 6.5L8.5 9.8v5.8c0 4.9 3.2 8.7 7.5 10 4.3-1.3 7.5-5.1 7.5-10V9.8L16 6.5z" fill="none" stroke="#ffffff" stroke-width="2" stroke-linejoin="round"/><path d="M12.5 15.8l2.4 2.4 4.8-4.8" fill="none" stroke="#ffffff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`

func (s *Server) handleFavicon(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	_, _ = w.Write([]byte(faviconSVG))
}

func (s *Server) handleCSS(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	_, _ = w.Write(assets.AppCSS)
}

func (s *Server) handleJS(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	_, _ = w.Write(assets.AppJS)
}

func (s *Server) handleOverview(w http.ResponseWriter, _ *http.Request) {
	stats, err := s.catalog.Stats()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "CATALOG_ERROR", err.Error())
		return
	}
	vaultPath := s.cfg.Local.Path
	if strings.TrimSpace(vaultPath) == "" {
		vaultPath = s.paths.VaultDir
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"version":          "v1",
		"host_id":          s.engine.HostID,
		"vault_path":       vaultPath,
		"encrypted":        s.localRepo.Encrypted(),
		"remotes_count":    len(s.cfg.Remotes),
		"default_scan_dir": s.defaultScanDir,
		"stats":            stats,
	})
}

func (s *Server) handleListSnapshots(w http.ResponseWriter, r *http.Request) {
	qv := r.URL.Query()
	var q catalog.FindQuery
	q.Query = strings.TrimSpace(qv.Get("q"))
	if p := strings.TrimSpace(qv.Get("path")); p != "" {
		if strings.ContainsAny(p, "*?[") {
			q.PathGlob = p
		} else {
			q.PathPrefix = p
		}
	}
	q.Project = strings.TrimSpace(qv.Get("project"))
	q.HostID = strings.TrimSpace(qv.Get("host"))
	q.Actor = strings.TrimSpace(qv.Get("actor"))
	q.Tag = strings.TrimSpace(qv.Get("tag"))
	q.Remote = strings.TrimSpace(qv.Get("remote"))

	if cls := strings.TrimSpace(qv.Get("class")); cls != "" {
		rc, err := cas.ParseRetentionClass(cls)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, "INVALID_CLASS", err.Error())
			return
		}
		q.RetentionClass = rc
	}

	q.Limit = defaultListLimit
	if ls := strings.TrimSpace(qv.Get("limit")); ls != "" {
		n, err := strconv.Atoi(ls)
		if err != nil || n <= 0 {
			s.writeError(w, http.StatusBadRequest, "INVALID_LIMIT", "limit must be a positive integer")
			return
		}
		if n > maxListLimit {
			n = maxListLimit
		}
		q.Limit = n
	}

	items, err := s.catalog.Find(q)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "CATALOG_ERROR", err.Error())
		return
	}
	if items == nil {
		items = []catalog.SnapshotSummary{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"snapshots": items,
		"count":     len(items),
	})
}

func (s *Server) handleGetSnapshot(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "INVALID_ID", "snapshot id is required")
		return
	}
	m, hasLocal, remotes, err := s.catalog.GetSnapshot(id)
	if err != nil {
		if errors.Is(err, catalog.ErrNotFound) {
			s.writeError(w, http.StatusNotFound, "NOT_FOUND", "snapshot not found")
			return
		}
		s.writeError(w, http.StatusInternalServerError, "CATALOG_ERROR", err.Error())
		return
	}
	if remotes == nil {
		remotes = []string{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"manifest":        m,
		"has_local_blobs": hasLocal,
		"remotes":         remotes,
	})
}

func (s *Server) handleDiffSnapshot(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "INVALID_ID", "snapshot id is required")
		return
	}
	toPath := strings.TrimSpace(r.URL.Query().Get("to"))
	res, err := s.engine.Diff(r.Context(), id, toPath)
	if err != nil {
		if errors.Is(err, catalog.ErrNotFound) || errors.Is(err, store.ErrNotFound) {
			s.writeError(w, http.StatusNotFound, "NOT_FOUND", err.Error())
			return
		}
		s.writeError(w, http.StatusBadRequest, "DIFF_FAILED", err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

type restoreRequest struct {
	To             string `json:"to"`
	DryRun         bool   `json:"dry_run"`
	Mirror         bool   `json:"mirror"`
	NoSafetyBackup bool   `json:"no_safety_backup"`
}

func (s *Server) handleRestoreSnapshot(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "INVALID_ID", "snapshot id is required")
		return
	}
	var req restoreRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()

	res, err := s.engine.Restore(r.Context(), snapshot.RestoreOptions{
		SnapshotID:     id,
		To:             strings.TrimSpace(req.To),
		DryRun:         req.DryRun,
		Mirror:         req.Mirror,
		NoSafetyBackup: req.NoSafetyBackup,
		Actor:          "human",
	})
	if err != nil {
		if errors.Is(err, catalog.ErrNotFound) || errors.Is(err, store.ErrNotFound) {
			s.writeError(w, http.StatusNotFound, "NOT_FOUND", err.Error())
			return
		}
		s.writeError(w, http.StatusBadRequest, "RESTORE_FAILED", err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

type remoteView struct {
	Name            string `json:"name"`
	Type            string `json:"type"`
	Target          string `json:"target"`
	Encrypt         bool   `json:"encrypt"`
	TrustPrivate    bool   `json:"trust_private"`
	ForceSingleHost bool   `json:"force_single_host"`
	IsSyncDir       bool   `json:"is_sync_dir"`
}

func (s *Server) handleListRemotes(w http.ResponseWriter, _ *http.Request) {
	sanitized := s.cfg.SanitizedCopy()
	out := make([]remoteView, 0, len(sanitized.Remotes))
	for _, r := range sanitized.Remotes {
		out = append(out, remoteView{
			Name:            r.Name,
			Type:            r.Type,
			Target:          describeRemoteTarget(r),
			Encrypt:         r.Encrypt,
			TrustPrivate:    r.TrustPrivate,
			ForceSingleHost: r.ForceSingleHost,
			IsSyncDir:       store.IsSyncDirType(r.Type),
		})
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"remotes": out,
		"count":   len(out),
	})
}

func describeRemoteTarget(r config.RemoteConfig) string {
	switch strings.ToLower(strings.TrimSpace(r.Type)) {
	case "server":
		return r.ServerURL
	case "s3":
		if r.Prefix != "" {
			return fmt.Sprintf("s3://%s/%s", r.Bucket, strings.TrimPrefix(r.Prefix, "/"))
		}
		return "s3://" + r.Bucket
	case "sftp":
		port := r.Port
		if port == 0 {
			port = 22
		}
		return fmt.Sprintf("sftp://%s:%d%s", r.Host, port, r.Path)
	case "webdav":
		return r.Endpoint
	case "rclone":
		if r.Path != "" {
			return r.RcloneRemote + ":" + r.Path
		}
		return r.RcloneRemote
	case "gdrive":
		scope := r.Scope
		if scope == "" {
			scope = "drive.file"
		}
		if r.Prefix != "" {
			return fmt.Sprintf("Google Drive (%s) / %s", scope, r.Prefix)
		}
		return fmt.Sprintf("Google Drive (%s)", scope)
	case "onedrive":
		acct := r.AccountType
		if acct == "" {
			acct = "personal"
		}
		if r.Prefix != "" {
			return fmt.Sprintf("OneDrive (%s) / %s", acct, r.Prefix)
		}
		return fmt.Sprintf("OneDrive (%s)", acct)
	default:
		if r.Path != "" {
			return r.Path
		}
		return "(auto-discovered)"
	}
}

type syncRequest struct {
	Remote      string   `json:"remote"`
	Direction   string   `json:"direction"`
	PullIndex   bool     `json:"pull_index"`
	SnapshotIDs []string `json:"snapshot_ids"`
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	if s.openRemote == nil {
		s.writeError(w, http.StatusNotImplemented, "SYNC_UNAVAILABLE", "remote sync opener is not configured")
		return
	}
	var req syncRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	dir := strings.ToLower(strings.TrimSpace(req.Direction))
	if dir == "" {
		dir = "push"
	}
	if dir != "push" && dir != "pull" {
		s.writeError(w, http.StatusBadRequest, "INVALID_DIRECTION", "direction must be push or pull")
		return
	}
	if dir == "push" && req.PullIndex {
		s.writeError(w, http.StatusBadRequest, "INVALID_OPTIONS", "pull_index is only valid for pull")
		return
	}

	remoteName := strings.TrimSpace(req.Remote)
	var targets []config.RemoteConfig
	if remoteName != "" {
		rc, ok := s.cfg.GetRemote(remoteName)
		if !ok {
			s.writeError(w, http.StatusNotFound, "REMOTE_NOT_FOUND", fmt.Sprintf("remote %q is not registered", remoteName))
			return
		}
		targets = []config.RemoteConfig{rc}
	} else {
		if len(s.cfg.Remotes) == 0 {
			s.writeError(w, http.StatusBadRequest, "NO_REMOTES", "no remotes registered in config")
			return
		}
		targets = s.cfg.Remotes
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()

	reports := make([]*syncer.SyncReport, 0, len(targets))
	for _, rc := range targets {
		remoteRepo, closeFn, err := s.openRemote(r.Context(), rc, dir == "push")
		if err != nil {
			s.writeError(w, http.StatusBadGateway, "REMOTE_OPEN_FAILED", err.Error())
			return
		}

		var rep *syncer.SyncReport
		var syncErr error
		if dir == "push" {
			rep, syncErr = syncer.Push(r.Context(), s.localRepo, s.catalog, remoteRepo, rc, syncer.PushOptions{
				SnapshotIDs:             req.SnapshotIDs,
				AllowPlaintextSensitive: false,
			})
		} else {
			rep, syncErr = syncer.Pull(r.Context(), s.localRepo, s.catalog, remoteRepo, rc, syncer.PullOptions{
				SnapshotIDs: req.SnapshotIDs,
				IndexOnly:   req.PullIndex,
			})
		}
		if closeFn != nil {
			closeFn()
		}
		if syncErr != nil {
			if errors.Is(syncErr, syncer.ErrSensitivePlaintextBlocked) {
				s.writeError(w, http.StatusConflict, "ERR_SENSITIVE_PLAINTEXT_BLOCKED", syncErr.Error())
				return
			}
			s.writeError(w, http.StatusBadGateway, "SYNC_FAILED", syncErr.Error())
			return
		}
		reports = append(reports, rep)
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"direction": dir,
		"reports":   reports,
	})
}

type scanRequest struct {
	Dir string `json:"dir"`
}

func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	var req scanRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	dir := strings.TrimSpace(req.Dir)
	if dir == "" {
		dir = s.defaultScanDir
	}
	if strings.HasPrefix(dir, "~/") || dir == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			if dir == "~" {
				dir = home
			} else {
				dir = filepath.Join(home, dir[2:])
			}
		}
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "INVALID_DIR", err.Error())
		return
	}
	matches, err := s.engine.Scan(r.Context(), absDir)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "SCAN_FAILED", err.Error())
		return
	}
	if matches == nil {
		matches = []snapshot.ScanMatch{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"dir":     absDir,
		"matches": matches,
		"count":   len(matches),
	})
}

type adoptRequest struct {
	Paths          []string `json:"paths"`
	Reason         string   `json:"reason"`
	RetentionClass string   `json:"retention_class"`
	Tags           []string `json:"tags"`
	PruneSource    bool     `json:"prune_source"`
	DryRun         bool     `json:"dry_run"`
}

func (s *Server) handleAdopt(w http.ResponseWriter, r *http.Request) {
	var req adoptRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	if len(req.Paths) == 0 {
		s.writeError(w, http.StatusBadRequest, "INVALID_PATHS", "at least one legacy file path is required")
		return
	}

	retClass := cas.RetentionClass(strings.TrimSpace(req.RetentionClass))
	if retClass == "" {
		retClass = cas.RetentionClass(s.cfg.Defaults.RetentionClass)
	}
	if retClass == "" {
		retClass = cas.RetentionWorking
	}
	if _, err := cas.ParseRetentionClass(string(retClass)); err != nil {
		s.writeError(w, http.StatusBadRequest, "INVALID_CLASS", err.Error())
		return
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()

	res, err := s.engine.Adopt(r.Context(), snapshot.AdoptOptions{
		Paths:          req.Paths,
		Reason:         strings.TrimSpace(req.Reason),
		RetentionClass: retClass,
		Tags:           req.Tags,
		Actor:          "human",
		PruneSource:    req.PruneSource,
		DryRun:         req.DryRun,
	})
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "ADOPT_FAILED", err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

func (s *Server) redact(msg string) string {
	if s.token != "" {
		msg = strings.ReplaceAll(msg, s.token, "[REDACTED]")
	}
	if s.redactFn != nil {
		msg = s.redactFn(msg)
	}
	return msg
}

func (s *Server) writeError(w http.ResponseWriter, status int, code, message string) {
	s.writeJSON(w, status, map[string]any{
		"error": s.redact(message),
		"code":  code,
	})
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"json encoding failed","code":"INTERNAL_ERROR"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}
