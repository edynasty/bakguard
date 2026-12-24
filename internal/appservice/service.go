package appservice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/bakguard/internal/agentkit"
	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/cli"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/crypto"
	"github.com/edynasty/bakguard/internal/daemon"
	"github.com/edynasty/bakguard/internal/policy"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/local"
	"github.com/edynasty/bakguard/internal/syncer"
	"github.com/edynasty/bakguard/internal/version"
)

const (
	defaultListLimit = 150
	maxListLimit     = 500
)

// Options configures a BakGuard application service instance.
type Options struct {
	ConfigPath     string
	DefaultScanDir string
	OnAuthPrompt   func(ev AuthPromptEvent)
}

// Service provides the full human-facing BakGuard workflow for the desktop app and local tools.
type Service struct {
	configPath     string
	defaultScanDir string
	onAuthPrompt   func(ev AuthPromptEvent)

	opMu sync.RWMutex

	syncMu         sync.Mutex
	syncProgressMu sync.RWMutex
	syncProgress   *syncer.ProgressSnapshot

	quickAuthMu     sync.Mutex
	quickAuthCancel context.CancelFunc
	quickAuthGen    uint64
}

func (s *Service) setSyncProgress(ps *syncer.ProgressSnapshot) {
	s.syncProgressMu.Lock()
	s.syncProgress = ps.Clone()
	s.syncProgressMu.Unlock()
}

func (s *Service) currentSyncProgress() *syncer.ProgressSnapshot {
	s.syncProgressMu.RLock()
	cp := s.syncProgress.Clone()
	s.syncProgressMu.RUnlock()
	return cp
}

// New constructs a Service using standard XDG/BakGuard paths unless overridden.
func New(opts Options) *Service {
	scanDir := strings.TrimSpace(opts.DefaultScanDir)
	if scanDir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			scanDir = home
		}
	}
	return &Service{
		configPath:     strings.TrimSpace(opts.ConfigPath),
		defaultScanDir: scanDir,
		onAuthPrompt:   opts.OnAuthPrompt,
	}
}

// SetAuthPromptHandler updates the callback invoked during interactive OAuth2 flows.
func (s *Service) SetAuthPromptHandler(fn func(ev AuthPromptEvent)) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.onAuthPrompt = fn
}

func (s *Service) resolvePaths() (config.Paths, error) {
	return config.ResolvePaths(expandTilde(s.configPath))
}

func (s *Service) loadConfigAndPaths() (*config.Config, config.Paths, error) {
	paths, err := s.resolvePaths()
	if err != nil {
		return nil, config.Paths{}, err
	}
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		return nil, paths, err
	}
	return cfg, paths, nil
}

func (s *Service) openLocalSession(ctx context.Context, withRemoteFetcher bool) (*config.Config, config.Paths, *cas.Repo, *catalog.Catalog, *snapshot.Engine, func(), error) {
	cfg, paths, err := s.loadConfigAndPaths()
	if err != nil {
		return nil, config.Paths{}, nil, nil, nil, func() {}, err
	}
	vaultPath := strings.TrimSpace(cfg.Local.Path)
	if vaultPath == "" {
		vaultPath = paths.VaultDir
	}
	st, err := local.New("local", "local", expandTilde(vaultPath))
	if err != nil {
		return nil, paths, nil, nil, nil, func() {}, err
	}
	repo, err := openCASRepo(ctx, st, cfg.Local.KeyFile, cfg.Local.PassphraseEnv)
	if err != nil {
		return nil, paths, nil, nil, nil, func() {}, fmt.Errorf("open local vault: %w", err)
	}
	cat, err := catalog.Open(paths.CatalogDB)
	if err != nil {
		return nil, paths, nil, nil, nil, func() {}, fmt.Errorf("open catalog: %w", err)
	}
	hostID, err := config.LoadOrCreateHostID(paths)
	if err != nil {
		_ = cat.Close()
		return nil, paths, nil, nil, nil, func() {}, err
	}
	eng := &snapshot.Engine{
		Repo:        repo,
		Catalog:     cat,
		HostID:      hostID,
		MaxFileSize: cfg.Defaults.MaxFileSize,
	}
	if withRemoteFetcher {
		eng.BlobFetcher = s.makeRemoteBlobFetcher(cfg, paths, cat)
	}
	cleanup := func() {
		_ = cat.Close()
	}
	return cfg, paths, repo, cat, eng, cleanup, nil
}

func (s *Service) makeRemoteBlobFetcher(cfg *config.Config, paths config.Paths, cat *catalog.Catalog) func(ctx context.Context, snapshotID, sha256Hex string, dst io.Writer) error {
	return func(ctx context.Context, snapshotID, sha256Hex string, dst io.Writer) error {
		_, _, remotes, err := cat.GetSnapshot(snapshotID)
		if err != nil {
			return err
		}
		var lastErr error
		for _, remoteName := range remotes {
			rc, ok := cfg.GetRemote(remoteName)
			if !ok {
				continue
			}
			remoteRepo, closeFn, err := s.openRemoteRepo(ctx, rc, paths, false)
			if err != nil {
				lastErr = err
				continue
			}
			getErr := remoteRepo.GetBlob(ctx, sha256Hex, dst)
			closeFn()
			if getErr == nil {
				return nil
			}
			lastErr = getErr
		}
		if lastErr != nil {
			return lastErr
		}
		return store.ErrNotFound
	}
}

// GetOverview returns vault initialization state, telemetry, recent snapshots, connectors, and agent status.
func (s *Service) GetOverview(ctx context.Context) (*OverviewResponse, error) {
	s.opMu.RLock()
	defer s.opMu.RUnlock()
	return s.getOverviewLocked(ctx)
}

func (s *Service) getOverviewLocked(ctx context.Context) (*OverviewResponse, error) {
	paths, err := s.resolvePaths()
	if err != nil {
		return nil, err
	}

	home, _ := os.UserHomeDir()
	agentRes, _ := agentkit.Status(agentkit.StatusOptions{Harness: "all", HomeDir: home})
	var harnesses []agentkit.HarnessResult
	if agentRes != nil {
		harnesses = agentRes.Results
	}

	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &OverviewResponse{
				Initialized:           false,
				Version:               version.Current().Version,
				VaultPath:             paths.VaultDir,
				ConfigPath:            paths.ConfigFile,
				DefaultRetentionClass: config.DefaultRetentionClass,
				MaxFileSize:           config.DefaultMaxFileSize,
				PrimaryTarget:         "local",
				KeepLocalCopy:         true,
				RoutingRules:          []config.RoutingRule{},
				AutoSyncRemotes:       []string{},
				DefaultScanDir:        s.defaultScanDir,
				RecentSnapshots:       []catalog.SnapshotSummary{},
				Connectors:            []ConnectorView{},
				AgentHarnesses:        harnesses,
			}, nil
		}
		return nil, err
	}

	vaultPath := strings.TrimSpace(cfg.Local.Path)
	if vaultPath == "" {
		vaultPath = paths.VaultDir
	}
	st, err := local.New("local", "local", expandTilde(vaultPath))
	if err != nil {
		return nil, err
	}
	repo, err := openCASRepo(ctx, st, cfg.Local.KeyFile, cfg.Local.PassphraseEnv)
	if err != nil {
		if errors.Is(err, cas.ErrRepoNotInitialized) {
			return &OverviewResponse{
				Initialized:           false,
				Version:               version.Current().Version,
				VaultPath:             vaultPath,
				ConfigPath:            paths.ConfigFile,
				DefaultRetentionClass: cfg.Defaults.RetentionClass,
				MaxFileSize:           cfg.Defaults.MaxFileSize,
				PrimaryTarget:         cfg.EffectivePrimaryTarget(),
				KeepLocalCopy:         cfg.KeepLocalCopyDefault(),
				RoutingRules:          nonNilRoutingRules(cfg.RoutingRules),
				AutoSyncRemotes:       nonNilStrings(cfg.Defaults.AutoSyncRemotes),
				DefaultScanDir:        s.defaultScanDir,
				RecentSnapshots:       []catalog.SnapshotSummary{},
				Connectors:            buildConnectorViews(cfg, paths, time.Now()),
				AgentHarnesses:        harnesses,
			}, nil
		}
		return nil, err
	}

	cat, err := catalog.Open(paths.CatalogDB)
	if err != nil {
		return nil, err
	}
	defer func() { _ = cat.Close() }()

	stats, err := cat.Stats()
	if err != nil {
		return nil, err
	}
	recent, err := cat.Find(catalog.FindQuery{Limit: 8})
	if err != nil {
		return nil, err
	}
	if recent == nil {
		recent = []catalog.SnapshotSummary{}
	}
	hostID, _ := config.LoadOrCreateHostID(paths)
	connectors := buildConnectorViews(cfg, paths, time.Now())

	return &OverviewResponse{
		Initialized:           true,
		Version:               version.Current().Version,
		HostID:                hostID,
		VaultPath:             vaultPath,
		ConfigPath:            paths.ConfigFile,
		Encrypted:             repo.Encrypted(),
		DefaultRetentionClass: cfg.Defaults.RetentionClass,
		MaxFileSize:           cfg.Defaults.MaxFileSize,
		PrimaryTarget:         cfg.EffectivePrimaryTarget(),
		KeepLocalCopy:         cfg.KeepLocalCopyDefault(),
		RoutingRules:          nonNilRoutingRules(cfg.RoutingRules),
		AutoSyncRemotes:       nonNilStrings(cfg.Defaults.AutoSyncRemotes),
		RemotesCount:          len(connectors),
		DefaultScanDir:        s.defaultScanDir,
		Stats:                 stats,
		RecentSnapshots:       recent,
		Connectors:            connectors,
		AgentHarnesses:        harnesses,
	}, nil
}

// InitVault initializes the local BakGuard vault, SQLite catalog, and config.yaml.
func (s *Service) InitVault(ctx context.Context, req InitVaultRequest) (*OverviewResponse, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	paths, err := s.resolvePaths()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		cfg = config.Default(paths)
	}

	vaultPath := expandTilde(strings.TrimSpace(req.Path))
	if vaultPath == "" {
		vaultPath = paths.VaultDir
	}
	if err := os.MkdirAll(vaultPath, 0o700); err != nil {
		return nil, fmt.Errorf("create vault directory: %w", err)
	}
	st, err := local.New("local", "local", vaultPath)
	if err != nil {
		return nil, err
	}

	_, readErr := cas.ReadRepoConfig(ctx, st)
	if errors.Is(readErr, cas.ErrRepoNotInitialized) {
		keyFile := ""
		if req.Encrypt {
			if err := config.EnsureCredentialsDir(paths); err != nil {
				return nil, err
			}
			keyFile = filepath.Join(paths.CredentialsDir, "local.key")
		}
		_, savedKey, initErr := initCASRepo(ctx, st, req.Encrypt, keyFile, "", "local", paths)
		if initErr != nil {
			return nil, initErr
		}
		cfg.Local.Encrypt = req.Encrypt
		cfg.Local.KeyFile = savedKey
	} else if readErr != nil {
		return nil, readErr
	}

	cfg.Local.Path = vaultPath
	if err := config.Save(paths.ConfigFile, cfg); err != nil {
		return nil, err
	}
	if _, err := config.LoadOrCreateHostID(paths); err != nil {
		return nil, err
	}
	cat, err := catalog.Open(paths.CatalogDB)
	if err != nil {
		return nil, err
	}
	_ = cat.Close()

	return s.getOverviewLocked(ctx)
}

// UpdateDefaults updates default retention tier, max file size, and auto-sync connector list.
func (s *Service) UpdateDefaults(ctx context.Context, req UpdateDefaultsRequest) (*OverviewResponse, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	cfg, paths, err := s.loadConfigAndPaths()
	if err != nil {
		return nil, err
	}
	if rc := strings.TrimSpace(req.RetentionClass); rc != "" {
		if _, err := cas.ParseRetentionClass(rc); err != nil {
			return nil, err
		}
		cfg.Defaults.RetentionClass = rc
	}
	if req.MaxFileSizeMB > 0 {
		cfg.Defaults.MaxFileSize = req.MaxFileSizeMB * 1024 * 1024
	}
	if req.AutoSyncRemotes != nil {
		valid := make([]string, 0, len(req.AutoSyncRemotes))
		for _, name := range req.AutoSyncRemotes {
			n := strings.TrimSpace(name)
			if n == "" {
				continue
			}
			if _, ok := cfg.GetRemote(n); ok && !slices.Contains(valid, n) {
				valid = append(valid, n)
			}
		}
		cfg.Defaults.AutoSyncRemotes = valid
	}

	if err := config.Save(paths.ConfigFile, cfg); err != nil {
		return nil, err
	}
	return s.getOverviewLocked(ctx)
}

// CheckPath evaluates BakGuard's deterministic backup decision gate on a target path.
func (s *Service) CheckPath(ctx context.Context, rawPath string) (*CheckPathResponse, error) {
	s.opMu.RLock()
	defer s.opMu.RUnlock()
	target := expandTilde(strings.TrimSpace(rawPath))
	if target == "" {
		return nil, errors.New("path is required")
	}
	absPath, err := filepath.Abs(target)
	if err != nil {
		return nil, err
	}

	info, statErr := os.Stat(absPath)
	resp := &CheckPathResponse{
		Path:   absPath,
		Exists: statErr == nil,
	}
	if statErr == nil {
		resp.IsDir = info.IsDir()
		resp.Size = info.Size()
	}

	paths, err := s.resolvePaths()
	if err != nil {
		return nil, err
	}

	var lookup policy.UnexpiredLookup
	if ci, err := os.Stat(paths.CatalogDB); err == nil && !ci.IsDir() {
		cat, openErr := catalog.Open(paths.CatalogDB)
		if openErr == nil {
			defer func() { _ = cat.Close() }()
			lookup = cat
		}
	}

	pol, err := policy.Check(absPath, lookup, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if pol != nil {
		resp.Policy = *pol
	}
	return resp, nil
}

// SaveSnapshot creates a local CAS snapshot and optionally pushes it to configured auto-sync connectors.
func (s *Service) SaveSnapshot(ctx context.Context, req SaveSnapshotRequest) (*SaveSnapshotResponse, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	target := expandTilde(strings.TrimSpace(req.Path))
	if target == "" {
		return nil, errors.New("path is required")
	}

	cfg, paths, localRepo, cat, eng, cleanup, err := s.openLocalSession(ctx, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	retClass := cas.RetentionClass(strings.TrimSpace(req.RetentionClass))
	if retClass == "" {
		retClass = cas.RetentionClass(cfg.Defaults.RetentionClass)
	}
	if retClass == "" {
		retClass = cas.RetentionWorking
	}
	if _, err := cas.ParseRetentionClass(string(retClass)); err != nil {
		return nil, err
	}

	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "Saved from BakGuard App"
	}

	saveOpts := snapshot.SaveOptions{
		Path:           target,
		Reason:         reason,
		RetentionClass: retClass,
		Tags:           cleanTags(req.Tags),
		Actor:          "human",
		Origin:         "human",
	}

	absTarget, _ := filepath.Abs(target)
	routeIn := config.RouteInput{
		Path:           absTarget,
		RetentionClass: string(retClass),
	}
	if chk, chkErr := policy.Check(absTarget, nil, time.Now()); chkErr == nil && chk != nil {
		routeIn.Sensitive = chk.Sensitive
	}
	decision := cfg.ResolveRoute(routeIn)

	var m *cas.ManifestV1
	out := &SaveSnapshotResponse{}

	if decision.PrimaryTarget != "local" && !decision.KeepLocalCopy {
		rc, ok := cfg.GetRemote(decision.PrimaryTarget)
		if !ok {
			return nil, fmt.Errorf("routed primary target %q is not registered", decision.PrimaryTarget)
		}
		if routeIn.Sensitive && !rc.Encrypt && !rc.TrustPrivate {
			return nil, syncer.ErrSensitivePlaintextBlocked
		}
		remoteRepo, closeFn, openErr := s.openRemoteRepo(ctx, rc, paths, true)
		var directErr error
		if openErr != nil {
			directErr = fmt.Errorf("open routed target %q: %w", rc.Name, openErr)
		} else {
			remoteEng := &snapshot.Engine{
				Repo:        remoteRepo,
				Catalog:     cat,
				HostID:      eng.HostID,
				MaxFileSize: eng.MaxFileSize,
			}
			m, directErr = remoteEng.Save(ctx, saveOpts)
			if directErr != nil {
				closeFn()
				if errors.Is(directErr, syncer.ErrSensitivePlaintextBlocked) {
					return nil, directErr
				}
			}
		}

		if directErr != nil {
			// Remote unavailable/expired in direct-to-remote mode: spool locally for daemon auto-sync.
			m, err = eng.Save(ctx, saveOpts)
			if err != nil {
				return nil, err
			}
			out.Manifest = m
			out.SyncWarning = fmt.Sprintf("direct target %q unavailable (%v); spooled locally for auto-sync", rc.Name, directErr)
			daemon.NotifySyncAsync(paths, rc.Name)
			return out, nil
		}

		var warnings []string
		if err := cat.SetHasLocalBlobs(m.SnapshotID, false); err != nil {
			warnings = append(warnings, fmt.Sprintf("update local-blob flag: %v", err))
		}
		if err := cat.MarkRemote(m.SnapshotID, rc.Name, time.Now().UTC()); err != nil {
			warnings = append(warnings, fmt.Sprintf("mark remote %q: %v", rc.Name, err))
		}
		out.Manifest = m

		for _, repName := range decision.ReplicateTo {
			repCfg, ok := cfg.GetRemote(repName)
			if !ok {
				continue
			}
			repRepo, closeRep, repErr := s.openRemoteRepo(ctx, repCfg, paths, true)
			if repErr != nil {
				warnings = append(warnings, fmt.Sprintf("%s: %v", repCfg.Name, repErr))
				continue
			}
			rep, pushErr := syncer.Push(ctx, remoteRepo, cat, repRepo, repCfg, syncer.PushOptions{
				SnapshotIDs:             []string{m.SnapshotID},
				AllowPlaintextSensitive: false,
			})
			closeRep()
			if pushErr != nil {
				warnings = append(warnings, fmt.Sprintf("%s: %v", repCfg.Name, pushErr))
				continue
			}
			out.SyncReports = append(out.SyncReports, rep)
		}
		closeFn()
		if len(warnings) > 0 {
			out.SyncWarning = strings.Join(warnings, "; ")
			daemon.NotifySyncAsync(paths, "")
		}
		return out, nil
	}

	m, err = eng.Save(ctx, saveOpts)
	if err != nil {
		return nil, err
	}
	out.Manifest = m

	var pushTargets []string
	if decision.PrimaryTarget != "local" {
		pushTargets = append(pushTargets, decision.PrimaryTarget)
	}
	if req.AutoSync || decision.PrimaryTarget != "local" {
		pushTargets = append(pushTargets, decision.ReplicateTo...)
	}
	syncedCount := 0
	var warnings []string
	if len(pushTargets) > 0 {
		for _, remoteName := range pushTargets {
			rc, ok := cfg.GetRemote(remoteName)
			if !ok {
				continue
			}
			remoteRepo, closeFn, openErr := s.openRemoteRepo(ctx, rc, paths, true)
			if openErr != nil {
				warnings = append(warnings, fmt.Sprintf("%s: %v", rc.Name, openErr))
				continue
			}
			rep, pushErr := syncer.Push(ctx, localRepo, cat, remoteRepo, rc, syncer.PushOptions{
				SnapshotIDs:             []string{m.SnapshotID},
				AllowPlaintextSensitive: false,
			})
			closeFn()
			if pushErr != nil {
				warnings = append(warnings, fmt.Sprintf("%s: %v", rc.Name, pushErr))
				continue
			}
			out.SyncReports = append(out.SyncReports, rep)
			syncedCount++
		}
		if len(warnings) > 0 {
			out.SyncWarning = strings.Join(warnings, "; ")
		}
	}
	if len(warnings) > 0 || (len(pushTargets) > 0 && syncedCount < len(pushTargets)) ||
		(len(pushTargets) == 0 && (cfg.EffectivePrimaryTarget() != "local" || len(cfg.Defaults.AutoSyncRemotes) > 0)) {
		daemon.NotifySyncAsync(paths, "")
	}

	return out, nil
}

// ListSnapshots queries the local FTS5 catalog.
func (s *Service) ListSnapshots(ctx context.Context, req ListSnapshotsRequest) (*ListSnapshotsResponse, error) {
	s.opMu.RLock()
	defer s.opMu.RUnlock()
	_, _, _, cat, _, cleanup, err := s.openLocalSession(ctx, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	var q catalog.FindQuery
	q.Query = strings.TrimSpace(req.Query)
	if p := strings.TrimSpace(req.Path); p != "" {
		if strings.ContainsAny(p, "*?[") {
			q.PathGlob = p
		} else {
			q.PathPrefix = p
		}
	}
	q.Project = strings.TrimSpace(req.Project)
	q.HostID = strings.TrimSpace(req.Host)
	q.Actor = strings.TrimSpace(req.Actor)
	q.Tag = strings.TrimSpace(req.Tag)
	q.Remote = strings.TrimSpace(req.Remote)
	if cls := strings.TrimSpace(req.Class); cls != "" {
		rc, err := cas.ParseRetentionClass(cls)
		if err != nil {
			return nil, err
		}
		q.RetentionClass = rc
	}
	q.Limit = req.Limit
	if q.Limit <= 0 {
		q.Limit = defaultListLimit
	}
	if q.Limit > maxListLimit {
		q.Limit = maxListLimit
	}

	items, err := cat.Find(q)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []catalog.SnapshotSummary{}
	}
	return &ListSnapshotsResponse{
		Snapshots: items,
		Count:     len(items),
	}, nil
}

// GetSnapshot returns full manifest details and remote sync status for one snapshot.
func (s *Service) GetSnapshot(ctx context.Context, id string) (*SnapshotDetailResponse, error) {
	s.opMu.RLock()
	defer s.opMu.RUnlock()
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("snapshot id is required")
	}
	_, _, _, cat, _, cleanup, err := s.openLocalSession(ctx, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	m, hasLocal, remotes, err := cat.GetSnapshot(id)
	if err != nil {
		return nil, err
	}
	if remotes == nil {
		remotes = []string{}
	}
	return &SnapshotDetailResponse{
		Manifest:      m,
		HasLocalBlobs: hasLocal,
		Remotes:       remotes,
	}, nil
}

// DiffSnapshot compares a snapshot against disk contents (auto-fetching remote blobs if needed).
func (s *Service) DiffSnapshot(ctx context.Context, id, toPath string) (*snapshot.DiffResult, error) {
	s.opMu.RLock()
	defer s.opMu.RUnlock()
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("snapshot id is required")
	}
	_, _, _, _, eng, cleanup, err := s.openLocalSession(ctx, true)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	return eng.Diff(ctx, id, expandTilde(strings.TrimSpace(toPath)))
}

// ListFileVersions returns all indexed snapshot versions for an exact source path, newest first.
func (s *Service) ListFileVersions(ctx context.Context, sourcePath string) (*ListSnapshotsResponse, error) {
	s.opMu.RLock()
	defer s.opMu.RUnlock()
	p := strings.TrimSpace(sourcePath)
	if p == "" {
		return nil, errors.New("source path is required")
	}
	_, _, _, cat, _, cleanup, err := s.openLocalSession(ctx, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	items, err := cat.Find(catalog.FindQuery{
		SourcePath: p,
		Limit:      200,
	})
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []catalog.SnapshotSummary{}
	}
	return &ListSnapshotsResponse{
		Snapshots: items,
		Count:     len(items),
	}, nil
}

// DiffTwoSnapshots compares two snapshot versions directly (fetching remote-only blobs on demand).
func (s *Service) DiffTwoSnapshots(ctx context.Context, baseID, targetID string) (*snapshot.DiffResult, error) {
	s.opMu.RLock()
	defer s.opMu.RUnlock()
	baseID = strings.TrimSpace(baseID)
	targetID = strings.TrimSpace(targetID)
	if baseID == "" || targetID == "" {
		return nil, errors.New("both base and target snapshot ids are required")
	}
	_, _, _, _, eng, cleanup, err := s.openLocalSession(ctx, true)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	return eng.DiffSnapshots(ctx, baseID, targetID)
}

// RestoreSnapshot previews or restores a snapshot onto disk with optional safety backup.
func (s *Service) RestoreSnapshot(ctx context.Context, req RestoreSnapshotRequest) (*snapshot.RestoreResult, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	id := strings.TrimSpace(req.SnapshotID)
	if id == "" {
		return nil, errors.New("snapshot id is required")
	}
	_, _, _, _, eng, cleanup, err := s.openLocalSession(ctx, true)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	return eng.Restore(ctx, snapshot.RestoreOptions{
		SnapshotID:     id,
		To:             expandTilde(strings.TrimSpace(req.To)),
		DryRun:         req.DryRun,
		Mirror:         req.Mirror,
		NoSafetyBackup: req.NoSafetyBackup,
		Actor:          "human",
	})
}

// DeleteSnapshot removes a snapshot manifest from the local vault and catalog (does not delete remotes).
func (s *Service) DeleteSnapshot(ctx context.Context, id string) error {
	_, err := s.DeleteSnapshotWithOptions(ctx, DeleteSnapshotRequest{
		SnapshotID: id,
		Mode:       "local_only",
	})
	return err
}

func resolveDeleteMode(mode string, deleteRemote bool) (string, error) {
	m := strings.ToLower(strings.TrimSpace(mode))
	switch m {
	case "":
		if deleteRemote {
			return "delete", nil
		}
		return "delete", nil
	case "delete", "free_local", "local_only":
		return m, nil
	default:
		return "", fmt.Errorf("invalid delete mode %q (expected delete, free_local, or local_only)", mode)
	}
}

// DeleteSnapshotWithOptions deletes a single snapshot (locally + synced remotes by default)
// or frees its local blobs while keeping the cloud backup and searchable index ("free_local").
func (s *Service) DeleteSnapshotWithOptions(ctx context.Context, req DeleteSnapshotRequest) (*DeleteSnapshotResponse, error) {
	id := strings.TrimSpace(req.SnapshotID)
	if id == "" {
		return nil, errors.New("snapshot id is required")
	}
	batchRes, err := s.DeleteSnapshotsBatch(ctx, DeleteSnapshotsBatchRequest{
		SnapshotIDs:  []string{id},
		Mode:         req.Mode,
		DeleteRemote: req.DeleteRemote,
	})
	if err != nil {
		return nil, err
	}
	if msg, failed := batchRes.Failed[id]; failed {
		return nil, errors.New(msg)
	}
	return &DeleteSnapshotResponse{
		SnapshotID:     id,
		Mode:           batchRes.Mode,
		LocalDeleted:   len(batchRes.DeletedIDs) > 0,
		Offloaded:      len(batchRes.OffloadedIDs) > 0,
		RemotesDeleted: batchRes.RemotesDeleted,
		ReclaimedBytes: batchRes.ReclaimedBytes,
	}, nil
}

// DeleteSnapshotsBatch removes or offloads multiple snapshots in one session, reusing each opened
// remote repository connection and running local blob GC once at the end to reclaim disk space.
func (s *Service) DeleteSnapshotsBatch(ctx context.Context, req DeleteSnapshotsBatchRequest) (*DeleteSnapshotsBatchResponse, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	mode, err := resolveDeleteMode(req.Mode, req.DeleteRemote)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{}, len(req.SnapshotIDs))
	ids := make([]string, 0, len(req.SnapshotIDs))
	for _, raw := range req.SnapshotIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, errors.New("at least one snapshot id is required")
	}

	cfg, paths, localRepo, cat, eng, cleanup, err := s.openLocalSession(ctx, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	openedRemotes := make(map[string]*cas.Repo)
	var closeFns []func()
	defer func() {
		for _, fn := range closeFns {
			fn()
		}
	}()

	getRemoteRepo := func(remoteName string) (*cas.Repo, bool, error) {
		if repo, ok := openedRemotes[remoteName]; ok {
			return repo, true, nil
		}
		rc, ok := cfg.GetRemote(remoteName)
		if !ok {
			return nil, false, nil
		}
		repo, closeFn, openErr := s.openRemoteRepo(ctx, rc, paths, false)
		if openErr != nil {
			return nil, true, openErr
		}
		openedRemotes[remoteName] = repo
		closeFns = append(closeFns, closeFn)
		return repo, true, nil
	}

	resp := &DeleteSnapshotsBatchResponse{
		Mode:       mode,
		DeletedIDs: make([]string, 0, len(ids)),
	}
	remoteDeletedSet := make(map[string]struct{})
	localTouched := false

	recordFail := func(id, msg string) {
		if resp.Failed == nil {
			resp.Failed = make(map[string]string)
		}
		resp.Failed[id] = msg
	}

	for _, id := range ids {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return resp, ctxErr
		}
		m, hasLocal, remotes, getErr := cat.GetSnapshot(id)
		if getErr != nil {
			recordFail(id, getErr.Error())
			continue
		}

		if mode == "free_local" {
			if len(remotes) == 0 {
				recordFail(id, "cannot free local space: snapshot has no cloud/remote backup")
				continue
			}
			if !hasLocal {
				// Already cloud-only; treat cleanly as offloaded without error.
				resp.OffloadedIDs = append(resp.OffloadedIDs, id)
				continue
			}
			if delErr := localRepo.DeleteManifest(ctx, m.HostID, m.SnapshotID); delErr != nil && !errors.Is(delErr, store.ErrNotFound) {
				recordFail(id, delErr.Error())
				continue
			}
			if setErr := cat.SetHasLocalBlobs(id, false); setErr != nil {
				recordFail(id, setErr.Error())
				continue
			}
			resp.OffloadedIDs = append(resp.OffloadedIDs, id)
			localTouched = true
			continue
		}

		// mode == "delete" (default: delete synced remotes + local) or "local_only".
		remoteFailed := false
		if mode == "delete" && len(remotes) > 0 {
			for _, remoteName := range remotes {
				remoteRepo, exists, openErr := getRemoteRepo(remoteName)
				if openErr != nil {
					recordFail(id, fmt.Sprintf("open remote %q: %v", remoteName, openErr))
					remoteFailed = true
					break
				}
				if !exists {
					continue
				}
				if delErr := remoteRepo.DeleteManifest(ctx, m.HostID, m.SnapshotID); delErr != nil && !errors.Is(delErr, store.ErrNotFound) {
					recordFail(id, fmt.Sprintf("delete remote %q: %v", remoteName, delErr))
					remoteFailed = true
					break
				}
				remoteDeletedSet[remoteName] = struct{}{}
			}
		}
		if remoteFailed {
			continue
		}

		if delErr := localRepo.DeleteManifest(ctx, m.HostID, m.SnapshotID); delErr != nil && !errors.Is(delErr, store.ErrNotFound) {
			recordFail(id, delErr.Error())
			continue
		}
		if delErr := cat.DeleteSnapshot(id); delErr != nil {
			recordFail(id, delErr.Error())
			continue
		}
		resp.DeletedIDs = append(resp.DeletedIDs, id)
		if hasLocal {
			localTouched = true
		}
	}

	// Reclaim unreferenced local encrypted blobs immediately whenever local copies were removed.
	if localTouched {
		if gcRes, gcErr := eng.GC(ctx, snapshot.GCOptions{
			GraceWindow:     -1,
			ForceSingleHost: true,
		}); gcErr == nil && gcRes != nil {
			resp.ReclaimedBytes = gcRes.ReclaimedBytes
		}
	}

	if len(remoteDeletedSet) > 0 {
		resp.RemotesDeleted = make([]string, 0, len(remoteDeletedSet))
		for name := range remoteDeletedSet {
			resp.RemotesDeleted = append(resp.RemotesDeleted, name)
		}
		slices.Sort(resp.RemotesDeleted)
	}
	return resp, nil
}

// ScanLegacy scans a directory read-only for scattered legacy backup files.
func (s *Service) ScanLegacy(ctx context.Context, dir string) (*ScanResponse, error) {
	s.opMu.RLock()
	defer s.opMu.RUnlock()
	_, _, _, _, eng, cleanup, err := s.openLocalSession(ctx, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	target := expandTilde(strings.TrimSpace(dir))
	if target == "" {
		target = s.defaultScanDir
	}
	absDir, err := filepath.Abs(target)
	if err != nil {
		return nil, err
	}
	matches, err := eng.Scan(ctx, absDir)
	if err != nil {
		return nil, err
	}
	if matches == nil {
		matches = []snapshot.ScanMatch{}
	}
	return &ScanResponse{
		Dir:     absDir,
		Matches: matches,
		Count:   len(matches),
	}, nil
}

// AdoptLegacy ingests selected legacy backup files into the local CAS vault.
func (s *Service) AdoptLegacy(ctx context.Context, req AdoptRequest) (*snapshot.AdoptResult, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	if len(req.Paths) == 0 {
		return nil, errors.New("at least one legacy file path is required")
	}
	cfg, paths, _, _, eng, cleanup, err := s.openLocalSession(ctx, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	retClass := cas.RetentionClass(strings.TrimSpace(req.RetentionClass))
	if retClass == "" {
		retClass = cas.RetentionClass(cfg.Defaults.RetentionClass)
	}
	if retClass == "" {
		retClass = cas.RetentionWorking
	}
	if _, err := cas.ParseRetentionClass(string(retClass)); err != nil {
		return nil, err
	}

	res, err := eng.Adopt(ctx, snapshot.AdoptOptions{
		Paths:          req.Paths,
		Reason:         strings.TrimSpace(req.Reason),
		RetentionClass: retClass,
		Tags:           cleanTags(req.Tags),
		Actor:          "human",
		PruneSource:    req.PruneSource,
		DryRun:         req.DryRun,
	})
	if err != nil {
		return nil, err
	}
	if !req.DryRun && res != nil && len(res.Items) > 0 {
		daemon.NotifySyncAsync(paths, "")
	}
	return res, nil
}

// GetAgentStatus reports BakGuard rules/skills/hooks installation status across AI harnesses.
func (s *Service) GetAgentStatus() (*agentkit.StatusResult, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return agentkit.Status(agentkit.StatusOptions{
		Harness: "all",
		HomeDir: home,
	})
}

// InstallAgentAssets installs or updates rules & skill (plus optional hook) for an AI agent harness.
func (s *Service) InstallAgentAssets(req InstallAgentRequest) (*agentkit.InstallResult, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	harness := strings.TrimSpace(req.Harness)
	if harness == "" {
		harness = "antigravity"
	}
	return agentkit.Install(agentkit.InstallOptions{
		Harness:  harness,
		WithHook: req.WithHook,
		HomeDir:  home,
	})
}

// UninstallAgentAssets removes BakGuard rules, skill, and optional hook for a harness (or "all" / "detected").
func (s *Service) UninstallAgentAssets(req UninstallAgentRequest) (*agentkit.InstallResult, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	harness := strings.TrimSpace(req.Harness)
	if harness == "" {
		return nil, errors.New("harness is required")
	}
	return agentkit.Uninstall(agentkit.InstallOptions{
		Harness:  harness,
		SkipHook: req.SkipHook,
		HomeDir:  home,
	})
}

// ToggleAgentComponent installs or uninstalls a single component ("rule", "skill", or "hook") for one harness.
func (s *Service) ToggleAgentComponent(req ToggleAgentComponentRequest) (*agentkit.HarnessResult, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return agentkit.SetComponent(agentkit.SetComponentOptions{
		Harness:   strings.TrimSpace(req.Harness),
		Component: strings.TrimSpace(req.Component),
		Enable:    req.Install,
		HomeDir:   home,
	})
}

func openCASRepo(ctx context.Context, st store.Store, keyFile, passphraseEnv string) (*cas.Repo, error) {
	repoCfg, err := cas.ReadRepoConfig(ctx, st)
	if err != nil {
		return nil, err
	}
	if repoCfg.Encryption.Mode == cas.EncryptionModeNone {
		return cas.OpenRepo(ctx, st, nil)
	}
	if kf := expandTilde(keyFile); kf != "" {
		dek, err := crypto.LoadKeyFile(kf)
		if err != nil {
			return nil, err
		}
		defer clear(dek)
		return cas.OpenRepo(ctx, st, dek)
	}
	if pe := strings.TrimSpace(passphraseEnv); pe != "" {
		if pass := os.Getenv(pe); pass != "" {
			return cas.OpenRepoWithPassphrase(ctx, st, pass)
		}
	}
	if kf := expandTilde(os.Getenv("BAKGUARD_KEYFILE")); kf != "" {
		dek, err := crypto.LoadKeyFile(kf)
		if err != nil {
			return nil, err
		}
		defer clear(dek)
		return cas.OpenRepo(ctx, st, dek)
	}
	if pass := os.Getenv("BAKGUARD_PASSPHRASE"); pass != "" && repoCfg.Encryption.KeyWrapParams() != nil {
		return cas.OpenRepoWithPassphrase(ctx, st, pass)
	}
	return nil, fmt.Errorf("%w: set key_file or passphrase_env", cas.ErrKeyRequired)
}

func initCASRepo(ctx context.Context, st store.Store, encrypt bool, keyFile, passphraseEnv, defaultKeyName string, paths config.Paths) (*cas.Repo, string, error) {
	if !encrypt {
		repo, err := cas.InitRepo(ctx, st, cas.InitOptions{Encrypt: false})
		return repo, "", err
	}
	kf := expandTilde(keyFile)
	pe := strings.TrimSpace(passphraseEnv)
	if kf != "" && pe != "" {
		return nil, "", errors.New("key_file and passphrase_env are mutually exclusive")
	}
	if pe != "" {
		pass := os.Getenv(pe)
		if pass == "" {
			return nil, "", fmt.Errorf("passphrase env %q is empty", pe)
		}
		repo, err := cas.InitRepo(ctx, st, cas.InitOptions{Encrypt: true, Passphrase: pass})
		return repo, "", err
	}
	if kf == "" {
		if err := config.EnsureCredentialsDir(paths); err != nil {
			return nil, "", err
		}
		kf = filepath.Join(paths.CredentialsDir, defaultKeyName+".key")
	}

	var dek []byte
	var err error
	if _, statErr := os.Stat(kf); statErr == nil {
		dek, err = crypto.LoadKeyFile(kf)
		if err != nil {
			return nil, "", err
		}
	} else if errors.Is(statErr, os.ErrNotExist) {
		dek, _, err = crypto.GenerateDEK()
		if err != nil {
			return nil, "", err
		}
		if err := crypto.SaveKeyFile(kf, dek); err != nil {
			clear(dek)
			return nil, "", err
		}
	} else {
		return nil, "", err
	}
	defer clear(dek)

	repo, err := cas.InitRepo(ctx, st, cas.InitOptions{Encrypt: true, DEK: dek})
	return repo, kf, err
}

func expandTilde(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			if trimmed == "~" {
				return home
			}
			return filepath.Join(home, trimmed[2:])
		}
	}
	return trimmed
}

func cleanTags(in []string) []string {
	out := make([]string, 0, len(in))
	for _, t := range in {
		v := strings.TrimSpace(t)
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return slices.Clone(in)
}

func closeStoreIfCloser(st store.Store) {
	if c, ok := st.(interface{ Close() error }); ok {
		_ = c.Close()
	}
}

// ensure cli store builders init() runs
var _ = cli.BuildStore
