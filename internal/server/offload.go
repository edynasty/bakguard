package server

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/crypto"
	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/gdrive"
	"github.com/edynasty/bakguard/internal/store/icloud"
	"github.com/edynasty/bakguard/internal/store/local"
	"github.com/edynasty/bakguard/internal/store/onedrive"
	rclonestore "github.com/edynasty/bakguard/internal/store/rclone"
	s3store "github.com/edynasty/bakguard/internal/store/s3"
	sftpstore "github.com/edynasty/bakguard/internal/store/sftp"
	"github.com/edynasty/bakguard/internal/store/webdav"
	"github.com/edynasty/bakguard/internal/syncer"
)

// OffloadStoreBuilder constructs a store.Store for a configured offload remote target.
type OffloadStoreBuilder func(ctx context.Context, r config.RemoteConfig) (store.Store, error)

// OffloadTargetResult records the redacted outcome of offloading to a single target.
type OffloadTargetResult struct {
	Name             string   `json:"name"`
	RemoteName       string   `json:"remote_name"`
	RemoteType       string   `json:"remote_type"`
	Mode             string   `json:"mode"`
	ManifestsSynced  []string `json:"manifests_synced,omitempty"`
	ManifestsSkipped []string `json:"manifests_skipped,omitempty"`
	BlobsTransferred int      `json:"blobs_transferred"`
	BlobsDeduped     int      `json:"blobs_deduped"`
	BytesTransferred int64    `json:"bytes_transferred"`
	Skipped          bool     `json:"skipped,omitempty"`
	Message          string   `json:"message,omitempty"`
	Error            string   `json:"error,omitempty"`
}

// OffloadSummary aggregates redacted results across configured offload targets.
type OffloadSummary struct {
	StartedAt  time.Time             `json:"started_at"`
	FinishedAt time.Time             `json:"finished_at"`
	Targets    []OffloadTargetResult `json:"targets"`
}

// RunOffloadOnce executes one additive, strictly encrypted offload pass over all configured targets.
func (s *Server) RunOffloadOnce(ctx context.Context) (*OffloadSummary, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.stopCtx.Err(); err != nil {
		return nil, err
	}

	s.offloadMu.Lock()
	defer s.offloadMu.Unlock()

	indices := make([]int, len(s.cfg.Offload))
	for i := range s.cfg.Offload {
		indices[i] = i
	}
	return s.runOffloadIndices(ctx, indices)
}

// StartOffloadLoop runs periodic background offload respecting each target's configured
// interval (defaulting to DefaultOffloadInterval = 15m) and exits cleanly on ctx.Done() or Close().
func (s *Server) StartOffloadLoop(ctx context.Context) {
	if len(s.cfg.Offload) == 0 {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}

	s.closeMu.Lock()
	if s.closed {
		s.closeMu.Unlock()
		return
	}
	loopCtx, cancel := context.WithCancel(ctx)
	stopWatch := context.AfterFunc(s.stopCtx, cancel)
	if loopCtx.Err() != nil {
		s.closeMu.Unlock()
		stopWatch()
		cancel()
		return
	}
	s.offloadWG.Add(1)
	s.closeMu.Unlock()

	go func() {
		defer s.offloadWG.Done()
		defer stopWatch()
		defer cancel()

		intervals := make([]time.Duration, len(s.cfg.Offload))
		nextRun := make([]time.Time, len(s.cfg.Offload))
		now := time.Now()
		for i, t := range s.cfg.Offload {
			d, err := parseOffloadInterval(t.Interval)
			if err != nil {
				s.logger.Printf("offload target %q: invalid interval %q (%v); using default %s", offloadTargetLabel(i, t), t.Interval, err, DefaultOffloadInterval)
				d = DefaultOffloadInterval
			}
			intervals[i] = d
			nextRun[i] = now.Add(d)
		}

		for {
			earliest := nextRun[0]
			for _, nr := range nextRun[1:] {
				if nr.Before(earliest) {
					earliest = nr
				}
			}
			wait := time.Until(earliest)
			if wait < 0 {
				wait = 0
			}

			timer := time.NewTimer(wait)
			select {
			case <-loopCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}

			tickNow := time.Now()
			var due []int
			for i := range nextRun {
				if !tickNow.Before(nextRun[i]) {
					due = append(due, i)
				}
			}
			if len(due) == 0 {
				continue
			}

			s.offloadMu.Lock()
			summary, err := s.runOffloadIndices(loopCtx, due)
			s.offloadMu.Unlock()

			s.logOffloadSummary(summary, err)

			after := time.Now()
			for _, idx := range due {
				nextRun[idx] = after.Add(intervals[idx])
			}
		}
	}()
}

func (s *Server) runOffloadIndices(ctx context.Context, indices []int) (*OffloadSummary, error) {
	started := time.Now().UTC()
	summary := &OffloadSummary{
		StartedAt: started,
		Targets:   make([]OffloadTargetResult, 0, len(indices)),
	}

	var errs []error
	for _, idx := range indices {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		if idx < 0 || idx >= len(s.cfg.Offload) {
			continue
		}
		res, err := s.runSingleOffload(ctx, idx, s.cfg.Offload[idx])
		summary.Targets = append(summary.Targets, res)
		if err != nil {
			errs = append(errs, err)
		}
	}
	summary.FinishedAt = time.Now().UTC()
	return summary, errors.Join(errs...)
}

func (s *Server) runSingleOffload(ctx context.Context, idx int, target OffloadTarget) (OffloadTargetResult, error) {
	label := offloadTargetLabel(idx, target)
	remoteCfg := target.Remote
	if strings.TrimSpace(remoteCfg.Name) == "" {
		remoteCfg.Name = label
	}

	res := OffloadTargetResult{
		Name:       label,
		RemoteName: remoteCfg.Name,
		RemoteType: strings.ToLower(strings.TrimSpace(remoteCfg.Type)),
		Mode:       s.mode,
	}

	secrets := collectRemoteSecrets(remoteCfg)
	redact := func(msg string) string {
		return config.Redact(msg, secrets...)
	}
	fail := func(err error) (OffloadTargetResult, error) {
		redactedMsg := redact(err.Error())
		res.Error = redactedMsg
		return res, errors.New(redactedMsg)
	}

	// Strict invariant: NEVER offload plaintext backups to cloud or external storage.
	if !remoteCfg.Encrypt {
		return fail(fmt.Errorf("offload target %q (%s): encryption is required (remote.encrypt must be true)", label, remoteCfg.Name))
	}

	keyFile := expandTilde(remoteCfg.KeyFile)
	passEnv := strings.TrimSpace(remoteCfg.PassphraseEnv)
	if keyFile != "" && passEnv != "" {
		return fail(fmt.Errorf("offload target %q: key_file and passphrase_env are mutually exclusive", label))
	}

	srcRepo := s.currentRepo()
	if s.indexed && srcRepo != nil {
		if srcDEK := srcRepo.DEK(); len(srcDEK) > 0 {
			secrets = append(secrets, hex.EncodeToString(srcDEK), base64.StdEncoding.EncodeToString(srcDEK))
			clear(srcDEK)
		}
		if keyFile == "" && passEnv == "" {
			return fail(fmt.Errorf("offload target %q: key_file or passphrase_env is required for encrypted offload", label))
		}
	}

	targetStore, err := s.resolveOffloadStore(ctx, remoteCfg)
	if err != nil {
		return fail(fmt.Errorf("offload target %q: build store: %w", label, err))
	}
	defer closeStoreIfCloser(targetStore)

	if !s.indexed || srcRepo == nil {
		res.Mode = "opaque-relay"
		return s.runOpaqueRelayOffload(ctx, label, targetStore, keyFile, passEnv, &res, redact)
	}

	res.Mode = "indexed"
	targetRepo, err := openOrInitEncryptedOffloadRepo(ctx, label, targetStore, keyFile, passEnv, &secrets)
	if err != nil {
		return fail(err)
	}
	if !targetRepo.Encrypted() {
		return fail(fmt.Errorf("offload target %q: target repository is unencrypted; refusing plaintext offload", label))
	}

	rep, err := syncer.Push(ctx, srcRepo, s.catalog, targetRepo, remoteCfg, syncer.PushOptions{})
	if rep != nil {
		res.ManifestsSynced = append([]string(nil), rep.ManifestsSynced...)
		res.ManifestsSkipped = append([]string(nil), rep.ManifestsSkipped...)
		res.BlobsTransferred = rep.BlobsTransferred
		res.BlobsDeduped = rep.BlobsDeduped
		res.BytesTransferred = rep.BytesTransferred
	}
	if err != nil {
		return fail(fmt.Errorf("offload target %q: push: %w", label, err))
	}
	return res, nil
}

func (s *Server) runOpaqueRelayOffload(
	ctx context.Context,
	label string,
	targetStore store.Store,
	keyFile string,
	passEnv string,
	res *OffloadTargetResult,
	redact func(string) string,
) (OffloadTargetResult, error) {
	fail := func(err error) (OffloadTargetResult, error) {
		msg := redact(err.Error())
		res.Error = msg
		return *res, errors.New(msg)
	}

	srcCfg, err := cas.ReadRepoConfig(ctx, s.store)
	if err != nil {
		return fail(fmt.Errorf("offload target %q: read source repo config: %w", label, err))
	}

	targetCfg, err := cas.ReadRepoConfig(ctx, targetStore)
	switch {
	case errors.Is(err, cas.ErrRepoNotInitialized):
		res.Skipped = true
		res.Message = "skipped in opaque-relay mode: target repository is uninitialized and server lacks repo_keyfile to initialize/re-encrypt"
		return *res, nil
	case err != nil:
		return fail(fmt.Errorf("offload target %q: read target repo config: %w", label, err))
	}

	if targetCfg.Encryption.Mode == "" || targetCfg.Encryption.Mode == cas.EncryptionModeNone {
		return fail(fmt.Errorf("offload target %q: target repository is unencrypted (mode=%s); refusing plaintext offload", label, targetCfg.Encryption.Mode))
	}

	if srcCfg.Encryption.KeyID == "" || targetCfg.Encryption.KeyID != srcCfg.Encryption.KeyID {
		res.Skipped = true
		res.Message = fmt.Sprintf(
			"skipped in opaque-relay mode: target key_id %q does not match source key_id %q and server lacks repo_keyfile to re-encrypt",
			targetCfg.Encryption.KeyID, srcCfg.Encryption.KeyID,
		)
		return *res, nil
	}

	// If a keyfile was explicitly provided, validate it matches the shared KeyID.
	if keyFile != "" {
		dek, loadErr := crypto.LoadKeyFile(keyFile)
		if loadErr != nil {
			return fail(fmt.Errorf("offload target %q: load key_file: %w", label, loadErr))
		}
		gotID := crypto.KeyID(dek)
		clear(dek)
		if gotID != targetCfg.Encryption.KeyID {
			return fail(fmt.Errorf("offload target %q: key_file key_id %s != target key_id %s", label, gotID, targetCfg.Encryption.KeyID))
		}
	} else if passEnv != "" && os.Getenv(passEnv) == "" {
		return fail(fmt.Errorf("offload target %q: passphrase environment variable %q is empty or unset", label, passEnv))
	}

	// Safe raw additive copy: both source and target share identical encrypted KeyID and objectKey AAD.
	blobs, err := s.store.List(ctx, "blobs/sha256/")
	if err != nil {
		return fail(fmt.Errorf("offload target %q: list source blobs: %w", label, err))
	}
	slices.SortFunc(blobs, func(a, b store.ObjectInfo) int { return strings.Compare(a.Key, b.Key) })
	for _, b := range blobs {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		if !isCanonicalCASBlobKey(b.Key) {
			continue
		}
		_, statErr := targetStore.Stat(ctx, b.Key)
		switch {
		case statErr == nil:
			res.BlobsDeduped++
		case errors.Is(statErr, store.ErrNotFound):
			n, copyErr := copyRawStoreObject(ctx, s.store, targetStore, b.Key, b.Size)
			if copyErr != nil {
				return fail(fmt.Errorf("offload target %q: copy raw blob %s: %w", label, b.Key, copyErr))
			}
			res.BlobsTransferred++
			res.BytesTransferred += n
		default:
			return fail(fmt.Errorf("offload target %q: stat target blob %s: %w", label, b.Key, statErr))
		}
	}

	manifests, err := s.store.List(ctx, "manifests/")
	if err != nil {
		return fail(fmt.Errorf("offload target %q: list source manifests: %w", label, err))
	}
	slices.SortFunc(manifests, func(a, b store.ObjectInfo) int { return strings.Compare(a.Key, b.Key) })
	for _, m := range manifests {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		_, snapID, ok := parseManifestObjectKey(m.Key)
		if !ok {
			continue
		}
		_, statErr := targetStore.Stat(ctx, m.Key)
		switch {
		case statErr == nil:
			res.ManifestsSkipped = append(res.ManifestsSkipped, snapID)
		case errors.Is(statErr, store.ErrNotFound):
			if _, copyErr := copyRawStoreObject(ctx, s.store, targetStore, m.Key, m.Size); copyErr != nil {
				return fail(fmt.Errorf("offload target %q: copy raw manifest %s: %w", label, m.Key, copyErr))
			}
			res.ManifestsSynced = append(res.ManifestsSynced, snapID)
		default:
			return fail(fmt.Errorf("offload target %q: stat target manifest %s: %w", label, m.Key, statErr))
		}
	}
	return *res, nil
}

func openOrInitEncryptedOffloadRepo(
	ctx context.Context,
	label string,
	targetStore store.Store,
	keyFile string,
	passEnv string,
	secrets *[]string,
) (*cas.Repo, error) {
	repoCfg, err := cas.ReadRepoConfig(ctx, targetStore)
	switch {
	case errors.Is(err, cas.ErrRepoNotInitialized):
		if passEnv != "" {
			pass := os.Getenv(passEnv)
			if pass == "" {
				return nil, fmt.Errorf("offload target %q: passphrase environment variable %q is empty or unset", label, passEnv)
			}
			*secrets = append(*secrets, pass)
			repo, initErr := cas.InitRepo(ctx, targetStore, cas.InitOptions{
				Encrypt:    true,
				Passphrase: pass,
			})
			if initErr != nil {
				return nil, fmt.Errorf("offload target %q: init encrypted repo: %w", label, initErr)
			}
			if dek := repo.DEK(); len(dek) > 0 {
				*secrets = append(*secrets, hex.EncodeToString(dek), base64.StdEncoding.EncodeToString(dek))
				clear(dek)
			}
			return repo, nil
		}

		dek, loadErr := crypto.LoadKeyFile(keyFile)
		if loadErr != nil {
			return nil, fmt.Errorf("offload target %q: load key_file %q: %w", label, keyFile, loadErr)
		}
		*secrets = append(*secrets, hex.EncodeToString(dek), base64.StdEncoding.EncodeToString(dek))
		defer clear(dek)

		repo, initErr := cas.InitRepo(ctx, targetStore, cas.InitOptions{
			Encrypt: true,
			DEK:     dek,
		})
		if initErr != nil {
			return nil, fmt.Errorf("offload target %q: init encrypted repo: %w", label, initErr)
		}
		return repo, nil

	case err != nil:
		return nil, fmt.Errorf("offload target %q: read repo config: %w", label, err)

	default:
		if repoCfg.Encryption.Mode == "" || repoCfg.Encryption.Mode == cas.EncryptionModeNone {
			return nil, fmt.Errorf("offload target %q: target repository is unencrypted (mode=%s); refusing plaintext offload", label, repoCfg.Encryption.Mode)
		}
		if passEnv != "" {
			pass := os.Getenv(passEnv)
			if pass == "" {
				return nil, fmt.Errorf("offload target %q: passphrase environment variable %q is empty or unset", label, passEnv)
			}
			*secrets = append(*secrets, pass)
			repo, openErr := cas.OpenRepoWithPassphrase(ctx, targetStore, pass)
			if openErr != nil {
				return nil, fmt.Errorf("offload target %q: open encrypted repo: %w", label, openErr)
			}
			if dek := repo.DEK(); len(dek) > 0 {
				*secrets = append(*secrets, hex.EncodeToString(dek), base64.StdEncoding.EncodeToString(dek))
				clear(dek)
			}
			return repo, nil
		}

		dek, loadErr := crypto.LoadKeyFile(keyFile)
		if loadErr != nil {
			return nil, fmt.Errorf("offload target %q: load key_file %q: %w", label, keyFile, loadErr)
		}
		*secrets = append(*secrets, hex.EncodeToString(dek), base64.StdEncoding.EncodeToString(dek))
		defer clear(dek)

		repo, openErr := cas.OpenRepo(ctx, targetStore, dek)
		if openErr != nil {
			return nil, fmt.Errorf("offload target %q: open encrypted repo: %w", label, openErr)
		}
		return repo, nil
	}
}

func copyRawStoreObject(ctx context.Context, src, dst store.Store, key string, knownSize int64) (int64, error) {
	rc, err := src.Get(ctx, key)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rc.Close() }()

	if knownSize >= 0 {
		if err := dst.Put(ctx, key, rc, knownSize); err != nil {
			return 0, err
		}
		return knownSize, nil
	}

	tmp, cleanup, err := createTempFile("bakguard-offload-raw-*")
	if err != nil {
		return 0, err
	}
	defer cleanup()

	n, err := io.Copy(tmp, rc)
	if err != nil {
		return 0, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	if err := dst.Put(ctx, key, tmp, n); err != nil {
		return 0, err
	}
	return n, nil
}

func (s *Server) resolveOffloadStore(ctx context.Context, r config.RemoteConfig) (store.Store, error) {
	s.offloadBuilderMu.RLock()
	builder := s.offloadBuilder
	s.offloadBuilderMu.RUnlock()
	if builder == nil {
		builder = defaultOffloadStoreBuilder
	}
	return builder(ctx, r)
}

func (s *Server) logOffloadSummary(summary *OffloadSummary, runErr error) {
	if s.logger == nil {
		return
	}
	if summary == nil {
		if runErr != nil {
			s.logger.Printf("offload run error: %v", runErr)
		}
		return
	}
	for _, t := range summary.Targets {
		switch {
		case t.Error != "":
			s.logger.Printf("offload target=%q type=%s mode=%s error=%s", t.Name, t.RemoteType, t.Mode, t.Error)
		case t.Skipped:
			s.logger.Printf("offload target=%q type=%s mode=%s skipped=true msg=%s", t.Name, t.RemoteType, t.Mode, t.Message)
		default:
			s.logger.Printf("offload target=%q type=%s mode=%s manifests_synced=%d skipped=%d blobs_transferred=%d deduped=%d bytes=%d",
				t.Name, t.RemoteType, t.Mode, len(t.ManifestsSynced), len(t.ManifestsSkipped), t.BlobsTransferred, t.BlobsDeduped, t.BytesTransferred)
		}
	}
}

func defaultOffloadStoreBuilder(_ context.Context, r config.RemoteConfig) (store.Store, error) {
	name := strings.TrimSpace(r.Name)
	switch strings.ToLower(strings.TrimSpace(r.Type)) {
	case "local":
		return local.New(name, "local", expandTilde(r.Path))
	case "mount":
		return local.New(name, "mount", expandTilde(r.Path))
	case "icloud":
		root := expandTilde(strings.TrimSpace(r.Path))
		if root == "" {
			var err error
			root, err = icloud.DiscoverRoot("")
			if err != nil {
				return nil, err
			}
		}
		return icloud.New(name, root)
	case "gdrive":
		return gdrive.NewAPIStore(name, gdrive.APIConfig{
			Name:           name,
			Prefix:         r.Prefix,
			RootFolderName: strings.TrimSpace(r.Path),
			BaseURL:        strings.TrimSpace(r.Endpoint),
			OAuth: gdrive.OAuthConfig{
				ClientID:     r.ClientID,
				ClientSecret: r.ClientSecret,
				Scope:        r.Scope,
				TokenFile:    resolveOffloadOAuthTokenFile(r, name),
			},
		})
	case "gdrive-sync":
		root := expandTilde(strings.TrimSpace(r.Path))
		if root == "" {
			var err error
			root, err = gdrive.DiscoverSyncRoot("")
			if err != nil {
				return nil, err
			}
		}
		return gdrive.NewSyncStore(name, root)
	case "onedrive":
		return onedrive.NewAPIStore(name, onedrive.APIConfig{
			Name:        name,
			Prefix:      r.Prefix,
			AccountType: r.AccountType,
			BaseURL:     strings.TrimSpace(r.Endpoint),
			OAuth: onedrive.OAuthConfig{
				ClientID:    r.ClientID,
				AccountType: r.AccountType,
				TenantID:    r.TenantID,
				Scope:       r.Scope,
				TokenFile:   resolveOffloadOAuthTokenFile(r, name),
			},
		})
	case "onedrive-sync":
		root := expandTilde(strings.TrimSpace(r.Path))
		if root == "" {
			var err error
			root, err = onedrive.DiscoverSyncRoot("")
			if err != nil {
				return nil, err
			}
		}
		return onedrive.NewSyncStore(name, root)
	case "sftp":
		return sftpstore.New(sftpstore.Config{
			Name:       name,
			Host:       r.Host,
			Port:       r.Port,
			User:       r.User,
			KeyPath:    expandTilde(r.KeyPath),
			RootPath:   r.Path,
			Passphrase: os.Getenv("BAKGUARD_SSH_PASSPHRASE"),
		})
	case "webdav":
		password := envValue(r.PasswordEnv)
		token := envValue(r.TokenEnv)
		if token == "" && strings.TrimSpace(r.TokenFile) != "" {
			raw, err := os.ReadFile(expandTilde(r.TokenFile))
			if err != nil {
				return nil, fmt.Errorf("webdav store: read token_file %q: %w", r.TokenFile, err)
			}
			token = strings.TrimSpace(string(raw))
		}
		return webdav.New(webdav.Config{
			Name:        name,
			Endpoint:    r.Endpoint,
			Prefix:      r.Prefix,
			Username:    r.Username,
			Password:    password,
			BearerToken: token,
		})
	case "s3":
		accessKey := strings.TrimSpace(r.Username)
		if accessKey == "" {
			accessKey = strings.TrimSpace(r.User)
		}
		if accessKey == "" {
			accessKey = strings.TrimSpace(os.Getenv("AWS_ACCESS_KEY_ID"))
		}
		secretKey := envValue(r.PasswordEnv)
		if secretKey == "" {
			secretKey = os.Getenv("AWS_SECRET_ACCESS_KEY")
		}
		return s3store.New(s3store.Config{
			Name:         name,
			Endpoint:     r.Endpoint,
			Bucket:       r.Bucket,
			Region:       r.Region,
			Prefix:       r.Prefix,
			AccessKey:    accessKey,
			SecretKey:    secretKey,
			SessionToken: os.Getenv("AWS_SESSION_TOKEN"),
		})
	case "rclone":
		return rclonestore.New(rclonestore.Config{
			Name:   name,
			Remote: r.RcloneRemote,
			Prefix: r.Prefix,
		})
	default:
		return nil, fmt.Errorf("unsupported offload store type %q", r.Type)
	}
}

func resolveOffloadOAuthTokenFile(r config.RemoteConfig, name string) string {
	if tf := expandTilde(r.TokenFile); tf != "" {
		return tf
	}
	if paths, err := config.ResolvePaths(""); err == nil {
		return filepath.Join(paths.CredentialsDir, name+".oauth.json")
	}
	return ""
}

func offloadTargetLabel(idx int, t OffloadTarget) string {
	if n := strings.TrimSpace(t.Name); n != "" {
		return n
	}
	if n := strings.TrimSpace(t.Remote.Name); n != "" {
		return n
	}
	return fmt.Sprintf("offload-%d", idx)
}

func parseOffloadInterval(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return DefaultOffloadInterval, nil
	}
	if strings.HasSuffix(s, "d") || strings.HasSuffix(s, "D") {
		days, err := strconv.ParseFloat(strings.TrimSpace(s[:len(s)-1]), 64)
		if err != nil || days <= 0 {
			return 0, fmt.Errorf("invalid day duration %q", raw)
		}
		return time.Duration(days * float64(24*time.Hour)), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, fmt.Errorf("interval %q must be positive", raw)
	}
	return d, nil
}

func collectRemoteSecrets(r config.RemoteConfig) []string {
	var out []string
	add := func(v string) {
		if v != "" {
			out = append(out, v)
		}
	}
	addURLPass := func(raw string) {
		if raw == "" || !strings.Contains(raw, "://") || !strings.Contains(raw, "@") {
			return
		}
		u, err := url.Parse(raw)
		if err != nil || u.User == nil {
			return
		}
		if pass, ok := u.User.Password(); ok {
			add(pass)
		}
	}

	add(r.ClientSecret)
	addURLPass(r.Endpoint)
	addURLPass(r.Path)
	addURLPass(r.ServerURL)
	add(envValue(r.PassphraseEnv))
	add(envValue(r.TokenEnv))
	add(envValue(r.PasswordEnv))
	add(os.Getenv("BAKGUARD_PASSPHRASE"))
	add(os.Getenv("AWS_SECRET_ACCESS_KEY"))
	add(os.Getenv("AWS_SESSION_TOKEN"))
	add(os.Getenv("BAKGUARD_SSH_PASSPHRASE"))
	if tf := expandTilde(r.TokenFile); tf != "" {
		if raw, err := os.ReadFile(tf); err == nil {
			add(strings.TrimSpace(string(raw)))
		}
	}
	return out
}

func envValue(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ""
	}
	return os.Getenv(trimmed)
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

func closeStoreIfCloser(s store.Store) {
	if s == nil {
		return
	}
	if c, ok := s.(io.Closer); ok {
		_ = c.Close()
	}
}
