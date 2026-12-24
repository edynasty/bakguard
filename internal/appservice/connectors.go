package appservice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/cli"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/daemon"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/gdrive"
	"github.com/edynasty/bakguard/internal/store/icloud"
	"github.com/edynasty/bakguard/internal/store/onedrive"
	rclonestore "github.com/edynasty/bakguard/internal/store/rclone"
	"github.com/edynasty/bakguard/internal/syncer"
)

var connectorCatalog = []ConnectorTypeSpec{
	// Private Server / AIO
	{Type: "server", Category: "private_server", SupportsEncryption: true},
	{Type: "sftp", Category: "private_server", SupportsEncryption: true, DefaultPort: 22},
	{Type: "webdav", Category: "private_server", SupportsEncryption: true},
	{Type: "s3", Category: "private_server", SupportsEncryption: true},
	// Cloud Drives
	{Type: "icloud", Category: "cloud", IsSyncDir: true, SupportsEncryption: true},
	{Type: "gdrive", Category: "cloud", SupportsOAuth: true, SupportsEncryption: true, DefaultScope: "drive.file"},
	{Type: "gdrive-sync", Category: "cloud", IsSyncDir: true, SupportsEncryption: true},
	{Type: "onedrive", Category: "cloud", SupportsOAuth: true, SupportsEncryption: true},
	{Type: "onedrive-sync", Category: "cloud", IsSyncDir: true, SupportsEncryption: true},
	{Type: "rclone", Category: "cloud", SupportsEncryption: true},
	// Local & Mounted NAS
	{Type: "local", Category: "local", SupportsEncryption: true},
	{Type: "mount", Category: "local", SupportsEncryption: true},
}

// ListConnectorCatalog returns metadata for all 12 supported storage connectors.
func (s *Service) ListConnectorCatalog() []ConnectorTypeSpec {
	out := make([]ConnectorTypeSpec, len(connectorCatalog))
	copy(out, connectorCatalog)
	return out
}

// DetectCloudAdapters probes macOS iCloud CloudDocs availability, built-in OAuth,
// Homebrew availability, and installed rclone remotes.
func (s *Service) DetectCloudAdapters(ctx context.Context) CloudAdapterEnv {
	env := CloudAdapterEnv{
		RcloneRemotes:        []string{},
		BrewAvailable:        findBrewBinary() != "",
		GDriveBuiltinOAuth:   gdrive.HasBuiltinCredentials(),
		OneDriveBuiltinOAuth: onedrive.HasBuiltinCredentials(),
	}
	if _, err := icloud.DiscoverRoot(""); err == nil {
		env.ICloudAvailable = true
		env.ICloudContainer = "iCloud Drive / BakGuard"
	}
	if bin := rclonestore.FindBinary(); bin != "" {
		env.RcloneInstalled = true
		env.RclonePath = bin
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		out, cmdErr := exec.CommandContext(runCtx, bin, "listremotes").Output()
		if cmdErr == nil {
			for _, line := range strings.Split(string(out), "\n") {
				rem := strings.TrimSuffix(strings.TrimSpace(line), ":")
				if rem != "" {
					env.RcloneRemotes = append(env.RcloneRemotes, rem)
				}
			}
		}
	}
	return env
}

// ListConnectors returns all configured remotes with sanitized fields and OAuth token status.
func (s *Service) ListConnectors(ctx context.Context) ([]ConnectorView, error) {
	cfg, paths, err := s.loadConfigAndPaths()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []ConnectorView{}, nil
		}
		return nil, err
	}
	return buildConnectorViews(cfg, paths, time.Now()), nil
}

// SaveConnector creates or updates a connector, securely persisting inline secrets to 0600 files.
func (s *Service) SaveConnector(ctx context.Context, req ConnectorSaveRequest) (*ConnectorSaveResponse, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	cfg, paths, err := s.loadConfigAndPaths()
	if err != nil {
		return nil, err
	}

	rc, secretsToRedact, err := buildRemoteConfigFromRequest(cfg, paths, req, true)
	if err != nil {
		return nil, err
	}

	initialized := false
	keyID := ""
	if req.InitRepo {
		st, err := cli.BuildStore(ctx, rc, paths)
		if err != nil {
			return nil, fmt.Errorf("%s", config.Redact(err.Error(), secretsToRedact...))
		}
		defer closeStoreIfCloser(st)

		repoCfg, readErr := cas.ReadRepoConfig(ctx, st)
		switch {
		case readErr == nil:
			repo, err := openCASRepo(ctx, st, rc.KeyFile, rc.PassphraseEnv)
			if err != nil {
				return nil, fmt.Errorf("%s", config.Redact(err.Error(), secretsToRedact...))
			}
			if rc.Encrypt != repo.Encrypted() {
				return nil, fmt.Errorf("remote %q is already initialized with encrypted=%v (requested encrypted=%v)", rc.Name, repo.Encrypted(), rc.Encrypt)
			}
			initialized = true
			keyID = repoCfg.Encryption.KeyID
		case errors.Is(readErr, cas.ErrRepoNotInitialized):
			repo, savedKey, err := initCASRepo(ctx, st, rc.Encrypt, rc.KeyFile, rc.PassphraseEnv, rc.Name, paths)
			if err != nil {
				return nil, fmt.Errorf("%s", config.Redact(err.Error(), secretsToRedact...))
			}
			if savedKey != "" {
				rc.KeyFile = savedKey
			}
			initialized = true
			keyID = repo.KeyID()
		default:
			return nil, fmt.Errorf("%s", config.Redact(readErr.Error(), secretsToRedact...))
		}
	}

	origName := strings.TrimSpace(req.OriginalName)
	if origName != "" && origName != rc.Name {
		cfg.RemoveRemote(origName)
		cfg.Defaults.AutoSyncRemotes = replaceString(cfg.Defaults.AutoSyncRemotes, origName, rc.Name)
	}
	cfg.UpsertRemote(rc)

	if req.AutoSync {
		if !slices.Contains(cfg.Defaults.AutoSyncRemotes, rc.Name) {
			cfg.Defaults.AutoSyncRemotes = append(cfg.Defaults.AutoSyncRemotes, rc.Name)
		}
	} else {
		cfg.Defaults.AutoSyncRemotes = removeString(cfg.Defaults.AutoSyncRemotes, rc.Name)
	}

	if err := config.Save(paths.ConfigFile, cfg); err != nil {
		return nil, err
	}

	views := buildConnectorViews(cfg, paths, time.Now())
	var saved ConnectorView
	for _, v := range views {
		if v.Name == rc.Name {
			saved = v
			break
		}
	}
	return &ConnectorSaveResponse{
		Connector:   saved,
		Initialized: initialized,
		KeyID:       keyID,
	}, nil
}

// TestConnector checks live reachability, latency, and CAS repository status for a saved or draft connector.
func (s *Service) TestConnector(ctx context.Context, req ConnectorTestRequest) (*ConnectorTestResponse, error) {
	cfg, paths, err := s.loadConfigAndPaths()
	if err != nil {
		return nil, err
	}

	var rc config.RemoteConfig
	var secretsToRedact []string
	var tempFiles []string
	defer func() {
		for _, f := range tempFiles {
			_ = os.Remove(f)
		}
	}()

	if req.Draft != nil {
		draft := *req.Draft
		if strings.TrimSpace(draft.Name) == "" {
			draft.Name = "draft-test"
		}
		var built config.RemoteConfig
		built, secretsToRedact, tempFiles, err = buildEphemeralRemoteConfig(cfg, paths, draft)
		if err != nil {
			return &ConnectorTestResponse{OK: false, Error: err.Error()}, nil
		}
		rc = built
	} else {
		name := strings.TrimSpace(req.Name)
		if name == "" {
			return nil, errors.New("connector name is required")
		}
		found, ok := cfg.GetRemote(name)
		if !ok {
			return nil, fmt.Errorf("connector %q is not registered", name)
		}
		rc = found
		if rc.ClientSecret != "" {
			secretsToRedact = append(secretsToRedact, rc.ClientSecret)
		}
	}

	start := time.Now()
	st, err := cli.BuildStore(ctx, rc, paths)
	if err != nil {
		return &ConnectorTestResponse{
			OK:        false,
			Reachable: false,
			LatencyMS: time.Since(start).Milliseconds(),
			Error:     config.Redact(err.Error(), secretsToRedact...),
		}, nil
	}
	defer closeStoreIfCloser(st)

	repoCfg, readErr := cas.ReadRepoConfig(ctx, st)
	latency := time.Since(start).Milliseconds()

	switch {
	case readErr == nil:
		enc := repoCfg.Encryption.Mode != cas.EncryptionModeNone
		return &ConnectorTestResponse{
			OK:              true,
			Reachable:       true,
			RepoInitialized: true,
			Encrypted:       enc,
			KeyID:           repoCfg.Encryption.KeyID,
			LatencyMS:       latency,
			Message:         "Connected and CAS repository verified",
		}, nil
	case errors.Is(readErr, cas.ErrRepoNotInitialized):
		// Verify list/read access works even before repo.json exists.
		if _, listErr := st.List(ctx, ""); listErr != nil && !errors.Is(listErr, store.ErrNotFound) {
			return &ConnectorTestResponse{
				OK:        false,
				Reachable: false,
				LatencyMS: time.Since(start).Milliseconds(),
				Error:     config.Redact(listErr.Error(), secretsToRedact...),
			}, nil
		}
		return &ConnectorTestResponse{
			OK:              true,
			Reachable:       true,
			RepoInitialized: false,
			Encrypted:       rc.Encrypt,
			LatencyMS:       time.Since(start).Milliseconds(),
			Message:         "Reachable (repository will initialize on first sync)",
		}, nil
	default:
		return &ConnectorTestResponse{
			OK:        false,
			Reachable: false,
			LatencyMS: latency,
			Error:     config.Redact(readErr.Error(), secretsToRedact...),
		}, nil
	}
}

// DeleteConnector removes a configured connector from config.yaml (does not delete remote data).
func (s *Service) DeleteConnector(ctx context.Context, name string) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("connector name is required")
	}
	cfg, paths, err := s.loadConfigAndPaths()
	if err != nil {
		return err
	}
	if !cfg.RemoveRemote(name) {
		return fmt.Errorf("connector %q not found", name)
	}
	cfg.Defaults.AutoSyncRemotes = removeString(cfg.Defaults.AutoSyncRemotes, name)
	return config.Save(paths.ConfigFile, cfg)
}

// SyncConnector runs additive push or pull against one or all connectors.
// It serializes on syncMu rather than opMu so read-only queries (such as ListSnapshots)
// remain responsive while long uploads are running.
func (s *Service) SyncConnector(ctx context.Context, req SyncRequest) (*SyncResponse, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	dir := strings.ToLower(strings.TrimSpace(req.Direction))
	if dir == "" {
		dir = "push"
	}
	if dir != "push" && dir != "pull" {
		return nil, errors.New("direction must be push or pull")
	}
	if dir == "push" && req.PullIndex {
		return nil, errors.New("pull_index is only valid for pull")
	}

	cfg, paths, localRepo, cat, eng, cleanup, err := s.openLocalSession(ctx, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	remoteName := strings.TrimSpace(req.Remote)
	var targets []config.RemoteConfig
	if remoteName != "" {
		rc, ok := cfg.GetRemote(remoteName)
		if !ok {
			return nil, fmt.Errorf("connector %q is not registered", remoteName)
		}
		targets = []config.RemoteConfig{rc}
	} else {
		if len(cfg.Remotes) == 0 {
			return nil, errors.New("no connectors configured")
		}
		targets = cfg.Remotes
	}

	if dir == "push" {
		defer s.setSyncProgress(nil)
	}

	reports := make([]*syncer.SyncReport, 0, len(targets))
	for _, rc := range targets {
		remoteRepo, closeFn, err := s.openRemoteRepo(ctx, rc, paths, dir == "push")
		if err != nil {
			return nil, fmt.Errorf("%s: %w", rc.Name, err)
		}
		var rep *syncer.SyncReport
		var syncErr error
		if dir == "push" {
			rep, syncErr = syncer.Push(ctx, localRepo, cat, remoteRepo, rc, syncer.PushOptions{
				SnapshotIDs:             req.SnapshotIDs,
				AllowPlaintextSensitive: false,
				Concurrency:             cfg.EffectiveDaemonConcurrency(),
				OnProgress: func(ps syncer.ProgressSnapshot) {
					s.setSyncProgress(&ps)
					daemon.ReportProgress(ctx, ps)
				},
			})
		} else {
			rep, syncErr = syncer.Pull(ctx, localRepo, cat, remoteRepo, rc, syncer.PullOptions{
				SnapshotIDs: req.SnapshotIDs,
				IndexOnly:   req.PullIndex,
			})
		}
		closeFn()
		if syncErr != nil {
			return nil, syncErr
		}
		reports = append(reports, rep)
	}

	var offloadedIDs []string
	if dir == "push" {
		s.opMu.Lock()
		offRep, offErr := syncer.OffloadSyncedLocal(ctx, cfg, localRepo, cat, func(gcCtx context.Context) (int64, error) {
			res, gcErr := eng.GC(gcCtx, snapshot.GCOptions{
				GraceWindow:     -1,
				ForceSingleHost: true,
			})
			if gcErr != nil {
				return 0, gcErr
			}
			return res.ReclaimedBytes, nil
		})
		s.opMu.Unlock()
		if offErr != nil {
			return nil, offErr
		}
		if offRep != nil {
			offloadedIDs = offRep.OffloadedIDs
		}
	}

	var aggStats *syncer.TransferStats
	if dir == "push" {
		for _, rep := range reports {
			if rep == nil || rep.Stats == nil {
				continue
			}
			if aggStats == nil {
				cp := *rep.Stats
				aggStats = &cp
			} else {
				aggStats.SnapshotsSynced += rep.Stats.SnapshotsSynced
				aggStats.SnapshotsSkipped += rep.Stats.SnapshotsSkipped
				aggStats.BlobsTransferred += rep.Stats.BlobsTransferred
				aggStats.BlobsDeduped += rep.Stats.BlobsDeduped
				aggStats.BytesTransferred += rep.Stats.BytesTransferred
				aggStats.DurationMs += rep.Stats.DurationMs
				if rep.Stats.PeakSpeedBps > aggStats.PeakSpeedBps {
					aggStats.PeakSpeedBps = rep.Stats.PeakSpeedBps
				}
				if aggStats.DurationMs > 0 {
					aggStats.AvgSpeedBps = float64(aggStats.BytesTransferred) / (float64(aggStats.DurationMs) / 1000.0)
				}
			}
		}
		if aggStats != nil {
			aggStats.OffloadedCount = len(offloadedIDs)
			daemon.ReportTransferStats(ctx, *aggStats)
		}
	}

	return &SyncResponse{
		Direction:    dir,
		Reports:      reports,
		OffloadedIDs: offloadedIDs,
		Stats:        aggStats,
	}, nil
}

// AuthConnectorLogin runs interactive OAuth2 login for a gdrive or onedrive connector.
func (s *Service) AuthConnectorLogin(ctx context.Context, name string) (*ConnectorAuthStatus, error) {
	cfg, paths, err := s.loadConfigAndPaths()
	if err != nil {
		return nil, err
	}
	rc, ok := cfg.GetRemote(strings.TrimSpace(name))
	if !ok {
		return nil, fmt.Errorf("connector %q not found", name)
	}
	rt := strings.ToLower(strings.TrimSpace(rc.Type))
	if rt != "gdrive" && rt != "onedrive" {
		return nil, fmt.Errorf("connector %q (%s) does not use OAuth login", rc.Name, rc.Type)
	}
	if err := config.EnsureCredentialsDir(paths); err != nil {
		return nil, err
	}
	tokenFile := resolveOAuthTokenFile(rc, paths)

	emit := s.onAuthPrompt
	switch rt {
	case "gdrive":
		_, err = gdrive.LoginPKCE(ctx, gdrive.OAuthConfig{
			ClientID:     rc.ClientID,
			ClientSecret: rc.ClientSecret,
			Scope:        rc.Scope,
			TokenFile:    tokenFile,
		}, func(authURL string) {
			if emit != nil {
				emit(AuthPromptEvent{
					Remote:  rc.Name,
					Type:    rt,
					AuthURL: authURL,
				})
			}
		})
	case "onedrive":
		_, err = onedrive.LoginPKCE(ctx, onedrive.OAuthConfig{
			ClientID:    rc.ClientID,
			AccountType: rc.AccountType,
			TenantID:    rc.TenantID,
			Scope:       rc.Scope,
			TokenFile:   tokenFile,
		}, func(authURL string) {
			if emit != nil {
				emit(AuthPromptEvent{
					Remote:  rc.Name,
					Type:    rt,
					AuthURL: authURL,
				})
			}
		})
	}
	if err != nil {
		return nil, err
	}
	daemon.NotifySyncAsync(paths, rc.Name)
	status := inspectAuthStatus(rc, paths, time.Now())
	return &status, nil
}

// AuthConnectorLogout removes persisted OAuth2 token file for a connector.
func (s *Service) AuthConnectorLogout(ctx context.Context, name string) (*ConnectorAuthStatus, error) {
	cfg, paths, err := s.loadConfigAndPaths()
	if err != nil {
		return nil, err
	}
	rc, ok := cfg.GetRemote(strings.TrimSpace(name))
	if !ok {
		return nil, fmt.Errorf("connector %q not found", name)
	}
	tokenFile := resolveOAuthTokenFile(rc, paths)
	if err := os.Remove(tokenFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	status := inspectAuthStatus(rc, paths, time.Now())
	return &status, nil
}

func (s *Service) openRemoteRepo(ctx context.Context, rc config.RemoteConfig, paths config.Paths, autoInit bool) (*cas.Repo, func(), error) {
	st, err := cli.BuildStore(ctx, rc, paths)
	if err != nil {
		return nil, func() {}, err
	}
	cleanup := func() { closeStoreIfCloser(st) }

	repo, err := openCASRepo(ctx, st, rc.KeyFile, rc.PassphraseEnv)
	if err == nil {
		return repo, cleanup, nil
	}
	if autoInit && errors.Is(err, cas.ErrRepoNotInitialized) {
		initRepo, _, initErr := initCASRepo(ctx, st, rc.Encrypt, rc.KeyFile, rc.PassphraseEnv, rc.Name, paths)
		if initErr != nil {
			cleanup()
			return nil, func() {}, initErr
		}
		return initRepo, cleanup, nil
	}
	cleanup()
	return nil, func() {}, err
}

func buildRemoteConfigFromRequest(cfg *config.Config, paths config.Paths, req ConnectorSaveRequest, persistSecrets bool) (config.RemoteConfig, []string, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" || strings.ContainsAny(name, "/\\\x00 \t") {
		return config.RemoteConfig{}, nil, fmt.Errorf("invalid connector name %q", req.Name)
	}
	rt := strings.ToLower(strings.TrimSpace(req.Type))
	if !cli.HasStoreBuilder(rt) {
		return config.RemoteConfig{}, nil, fmt.Errorf("unsupported connector type %q", req.Type)
	}

	var prev config.RemoteConfig
	lookupName := strings.TrimSpace(req.OriginalName)
	if lookupName == "" {
		lookupName = name
	}
	prev, hasPrev := cfg.GetRemote(lookupName)

	var secrets []string
	rc := config.RemoteConfig{
		Name:            name,
		Type:            rt,
		Path:            expandTilde(strings.TrimSpace(req.Path)),
		Endpoint:        strings.TrimSpace(req.Endpoint),
		Bucket:          strings.TrimSpace(req.Bucket),
		Region:          strings.TrimSpace(req.Region),
		Prefix:          strings.TrimSpace(req.Prefix),
		Host:            strings.TrimSpace(req.Host),
		Port:            req.Port,
		User:            strings.TrimSpace(req.User),
		KeyPath:         expandTilde(strings.TrimSpace(req.KeyPath)),
		ServerURL:       strings.TrimSpace(req.ServerURL),
		TokenEnv:        strings.TrimSpace(req.TokenEnv),
		TokenFile:       expandTilde(strings.TrimSpace(req.TokenFile)),
		Username:        strings.TrimSpace(req.Username),
		PasswordEnv:     strings.TrimSpace(req.PasswordEnv),
		PasswordFile:    expandTilde(strings.TrimSpace(req.PasswordFile)),
		AccountType:     strings.TrimSpace(req.AccountType),
		TenantID:        strings.TrimSpace(req.TenantID),
		Scope:           strings.TrimSpace(req.Scope),
		ClientID:        strings.TrimSpace(req.ClientID),
		ClientSecret:    strings.TrimSpace(req.ClientSecret),
		RcloneRemote:    strings.TrimSpace(req.RcloneRemote),
		Encrypt:         req.Encrypt,
		KeyFile:         expandTilde(strings.TrimSpace(req.KeyFile)),
		PassphraseEnv:   strings.TrimSpace(req.PassphraseEnv),
		TrustPrivate:    req.TrustPrivate,
		ForceSingleHost: req.ForceSingleHost,
	}

	// Preserve existing secret references on edit when left empty by the UI.
	if hasPrev {
		if rc.ClientSecret == "" || rc.ClientSecret == config.RedactedPlaceholder {
			rc.ClientSecret = prev.ClientSecret
		}
		if rc.TokenFile == "" && strings.TrimSpace(req.InlineToken) == "" {
			rc.TokenFile = prev.TokenFile
		}
		if rc.PasswordFile == "" && strings.TrimSpace(req.InlinePassword) == "" {
			rc.PasswordFile = prev.PasswordFile
		}
		if rc.KeyFile == "" && rc.Encrypt && rc.PassphraseEnv == "" {
			rc.KeyFile = prev.KeyFile
		}
		rc.RetentionOverrides = prev.RetentionOverrides
	}

	if rc.ClientSecret != "" {
		secrets = append(secrets, rc.ClientSecret)
	}
	if tok := strings.TrimSpace(req.InlineToken); tok != "" {
		secrets = append(secrets, tok)
		if persistSecrets {
			if err := config.EnsureCredentialsDir(paths); err != nil {
				return config.RemoteConfig{}, secrets, err
			}
			dest := filepath.Join(paths.CredentialsDir, name+".token")
			if err := writeSecretFile(dest, tok); err != nil {
				return config.RemoteConfig{}, secrets, err
			}
			rc.TokenFile = dest
		}
	}
	if pass := strings.TrimSpace(req.InlinePassword); pass != "" {
		secrets = append(secrets, pass)
		if persistSecrets {
			if err := config.EnsureCredentialsDir(paths); err != nil {
				return config.RemoteConfig{}, secrets, err
			}
			dest := filepath.Join(paths.CredentialsDir, name+".secret")
			if err := writeSecretFile(dest, pass); err != nil {
				return config.RemoteConfig{}, secrets, err
			}
			rc.PasswordFile = dest
		}
	}

	if rc.Type == "icloud" && rc.Path == "" && rc.Prefix != "" {
		if root, err := icloud.DiscoverRoot(""); err == nil {
			cleanPrefix := strings.Trim(strings.TrimSpace(rc.Prefix), "/\\")
			if cleanPrefix != "" && !strings.Contains(cleanPrefix, "..") {
				rc.Path = filepath.Join(filepath.Dir(root), filepath.FromSlash(cleanPrefix))
			}
		}
	}

	if rc.KeyFile != "" || rc.PassphraseEnv != "" {
		rc.Encrypt = true
	}
	if rc.Encrypt && rc.KeyFile == "" && rc.PassphraseEnv == "" && persistSecrets {
		if err := config.EnsureCredentialsDir(paths); err != nil {
			return config.RemoteConfig{}, secrets, err
		}
		rc.KeyFile = filepath.Join(paths.CredentialsDir, name+".key")
	}

	return rc, secrets, nil
}

func buildEphemeralRemoteConfig(cfg *config.Config, paths config.Paths, req ConnectorSaveRequest) (config.RemoteConfig, []string, []string, error) {
	rc, secrets, err := buildRemoteConfigFromRequest(cfg, paths, req, false)
	if err != nil {
		return config.RemoteConfig{}, secrets, nil, err
	}
	var tempFiles []string
	if tok := strings.TrimSpace(req.InlineToken); tok != "" {
		f, err := writeTempSecretFile("bakguard-test-tok-*", tok)
		if err != nil {
			return config.RemoteConfig{}, secrets, tempFiles, err
		}
		tempFiles = append(tempFiles, f)
		rc.TokenFile = f
	}
	if pass := strings.TrimSpace(req.InlinePassword); pass != "" {
		f, err := writeTempSecretFile("bakguard-test-sec-*", pass)
		if err != nil {
			return config.RemoteConfig{}, secrets, tempFiles, err
		}
		tempFiles = append(tempFiles, f)
		rc.PasswordFile = f
	}
	return rc, secrets, tempFiles, nil
}

func writeSecretFile(path, secret string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(secret+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func writeTempSecretFile(pattern, secret string) (string, error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", err
	}
	path := f.Name()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if _, err := f.WriteString(secret + "\n"); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func buildConnectorViews(cfg *config.Config, paths config.Paths, now time.Time) []ConnectorView {
	if cfg == nil {
		return []ConnectorView{}
	}
	sanitized := cfg.SanitizedCopy()
	out := make([]ConnectorView, 0, len(sanitized.Remotes))
	for i, sr := range sanitized.Remotes {
		orig := cfg.Remotes[i]
		out = append(out, ConnectorView{
			Name:            sr.Name,
			Type:            sr.Type,
			Category:        connectorCategory(sr.Type),
			Target:          describeConnectorTarget(sr),
			Path:            sr.Path,
			Endpoint:        sr.Endpoint,
			Bucket:          sr.Bucket,
			Region:          sr.Region,
			Prefix:          sr.Prefix,
			Host:            sr.Host,
			Port:            sr.Port,
			User:            sr.User,
			KeyPath:         sr.KeyPath,
			ServerURL:       sr.ServerURL,
			TokenEnv:        sr.TokenEnv,
			TokenFile:       sr.TokenFile,
			Username:        sr.Username,
			PasswordEnv:     sr.PasswordEnv,
			PasswordFile:    sr.PasswordFile,
			AccountType:     sr.AccountType,
			TenantID:        sr.TenantID,
			Scope:           sr.Scope,
			ClientID:        sr.ClientID,
			HasClientSecret: strings.TrimSpace(orig.ClientSecret) != "",
			HasTokenFile:    fileExists(orig.TokenFile),
			HasPasswordFile: fileExists(orig.PasswordFile),
			RcloneRemote:    sr.RcloneRemote,
			Encrypt:         sr.Encrypt,
			KeyFile:         sr.KeyFile,
			PassphraseEnv:   sr.PassphraseEnv,
			TrustPrivate:    sr.TrustPrivate,
			ForceSingleHost: sr.ForceSingleHost,
			IsSyncDir:       store.IsSyncDirType(sr.Type),
			AutoSync:        slices.Contains(cfg.Defaults.AutoSyncRemotes, sr.Name),
			Auth:            inspectAuthStatus(orig, paths, now),
		})
	}
	return out
}

func inspectAuthStatus(rc config.RemoteConfig, paths config.Paths, now time.Time) ConnectorAuthStatus {
	rt := strings.ToLower(strings.TrimSpace(rc.Type))
	if rt != "gdrive" && rt != "onedrive" {
		return ConnectorAuthStatus{Supported: false}
	}
	tokenFile := resolveOAuthTokenFile(rc, paths)
	st := ConnectorAuthStatus{
		Supported: true,
		TokenFile: tokenFile,
	}
	switch rt {
	case "gdrive":
		tok, err := gdrive.LoadToken(tokenFile)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				st.Error = config.Redact(err.Error(), rc.ClientSecret)
			}
			return st
		}
		st.Authenticated = strings.TrimSpace(tok.AccessToken) != "" || strings.TrimSpace(tok.RefreshToken) != ""
		st.Valid = st.Authenticated && tok.Valid(now)
		st.Expired = st.Authenticated && !st.Valid
		st.HasRefresh = strings.TrimSpace(tok.RefreshToken) != ""
		st.Scope = tok.Scope
		if !tok.Expiry.IsZero() {
			st.Expiry = tok.Expiry.UTC().Format(time.RFC3339)
		}
	case "onedrive":
		tok, err := onedrive.LoadToken(tokenFile)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				st.Error = err.Error()
			}
			return st
		}
		st.Authenticated = strings.TrimSpace(tok.AccessToken) != "" || strings.TrimSpace(tok.RefreshToken) != ""
		st.Valid = st.Authenticated && tok.Valid(now)
		st.Expired = st.Authenticated && !st.Valid
		st.HasRefresh = strings.TrimSpace(tok.RefreshToken) != ""
		st.Scope = tok.Scope
		if !tok.Expiry.IsZero() {
			st.Expiry = tok.Expiry.UTC().Format(time.RFC3339)
		}
	}
	return st
}

func resolveOAuthTokenFile(r config.RemoteConfig, paths config.Paths) string {
	if tf := expandTilde(r.TokenFile); tf != "" {
		return tf
	}
	return filepath.Join(paths.CredentialsDir, r.Name+".oauth.json")
}

func connectorCategory(t string) string {
	norm := strings.ToLower(strings.TrimSpace(t))
	for _, spec := range connectorCatalog {
		if spec.Type == norm {
			return spec.Category
		}
	}
	return "local"
}

func describeConnectorTarget(r config.RemoteConfig) string {
	switch strings.ToLower(strings.TrimSpace(r.Type)) {
	case "server":
		if r.ServerURL != "" {
			return r.ServerURL
		}
		return r.Endpoint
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
	case "icloud":
		if r.Prefix != "" {
			return fmt.Sprintf("iCloud Drive / %s", strings.Trim(r.Prefix, "/"))
		}
		if r.Path != "" {
			if idx := strings.Index(r.Path, "com~apple~CloudDocs/"); idx >= 0 {
				rel := strings.TrimPrefix(r.Path[idx+len("com~apple~CloudDocs/"):], "/")
				if rel != "" {
					return fmt.Sprintf("iCloud Drive / %s", rel)
				}
			}
			return r.Path
		}
		return "iCloud Drive / BakGuard"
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
		return "Auto-discovered"
	}
}

func fileExists(p string) bool {
	ep := expandTilde(strings.TrimSpace(p))
	if ep == "" {
		return false
	}
	info, err := os.Stat(ep)
	return err == nil && !info.IsDir()
}

func removeString(list []string, target string) []string {
	out := make([]string, 0, len(list))
	for _, v := range list {
		if v != target {
			out = append(out, v)
		}
	}
	return out
}

func replaceString(list []string, oldVal, newVal string) []string {
	out := make([]string, 0, len(list))
	for _, v := range list {
		if v == oldVal {
			if !slices.Contains(out, newVal) {
				out = append(out, newVal)
			}
		} else if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}
