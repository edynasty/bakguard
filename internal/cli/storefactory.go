package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/crypto"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/gdrive"
	"github.com/edynasty/bakguard/internal/store/icloud"
	"github.com/edynasty/bakguard/internal/store/local"
	"github.com/edynasty/bakguard/internal/store/onedrive"
	rclonestore "github.com/edynasty/bakguard/internal/store/rclone"
	s3store "github.com/edynasty/bakguard/internal/store/s3"
	"github.com/edynasty/bakguard/internal/store/serverclient"
	sftpstore "github.com/edynasty/bakguard/internal/store/sftp"
	"github.com/edynasty/bakguard/internal/store/webdav"
	"github.com/edynasty/bakguard/internal/syncer"
)

// StoreBuilder constructs a store.Store from a registered RemoteConfig and resolved Paths.
type StoreBuilder func(ctx context.Context, r config.RemoteConfig, paths config.Paths) (store.Store, error)

var (
	storeBuildersMu sync.RWMutex
	storeBuilders   = make(map[string]StoreBuilder)
)

// RegisterStoreBuilder registers a StoreBuilder for storeType in the global CLI registry.
func RegisterStoreBuilder(storeType string, fn StoreBuilder) {
	norm := strings.ToLower(strings.TrimSpace(storeType))
	if norm == "" || fn == nil {
		return
	}
	storeBuildersMu.Lock()
	defer storeBuildersMu.Unlock()
	storeBuilders[norm] = fn
}

// HasStoreBuilder reports whether storeType has a registered builder.
func HasStoreBuilder(storeType string) bool {
	norm := strings.ToLower(strings.TrimSpace(storeType))
	storeBuildersMu.RLock()
	defer storeBuildersMu.RUnlock()
	_, ok := storeBuilders[norm]
	return ok
}

// BuildStore constructs a store.Store using the registered builder for r.Type.
func BuildStore(ctx context.Context, r config.RemoteConfig, paths config.Paths) (store.Store, error) {
	norm := strings.ToLower(strings.TrimSpace(r.Type))
	storeBuildersMu.RLock()
	fn, ok := storeBuilders[norm]
	storeBuildersMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unsupported store type %q", r.Type)
	}
	return fn(ctx, r, paths)
}

func init() {
	RegisterStoreBuilder("local", func(_ context.Context, r config.RemoteConfig, _ config.Paths) (store.Store, error) {
		return local.New(r.Name, "local", expandTilde(r.Path))
	})
	RegisterStoreBuilder("mount", func(_ context.Context, r config.RemoteConfig, _ config.Paths) (store.Store, error) {
		return local.New(r.Name, "mount", expandTilde(r.Path))
	})
	RegisterStoreBuilder("icloud", func(_ context.Context, r config.RemoteConfig, _ config.Paths) (store.Store, error) {
		root := expandTilde(strings.TrimSpace(r.Path))
		if root == "" {
			var err error
			root, err = icloud.DiscoverRoot("")
			if err != nil {
				return nil, err
			}
		}
		return icloud.New(r.Name, root)
	})
	RegisterStoreBuilder("gdrive", func(_ context.Context, r config.RemoteConfig, paths config.Paths) (store.Store, error) {
		return gdrive.NewAPIStore(r.Name, gdrive.APIConfig{
			Name:           r.Name,
			Prefix:         r.Prefix,
			RootFolderName: strings.TrimSpace(r.Path),
			BaseURL:        strings.TrimSpace(r.Endpoint),
			OAuth: gdrive.OAuthConfig{
				ClientID:     r.ClientID,
				ClientSecret: r.ClientSecret,
				Scope:        r.Scope,
				TokenFile:    resolveOAuthTokenFile(r, paths),
			},
		})
	})
	RegisterStoreBuilder("gdrive-sync", func(_ context.Context, r config.RemoteConfig, _ config.Paths) (store.Store, error) {
		root := expandTilde(strings.TrimSpace(r.Path))
		if root == "" {
			var err error
			root, err = gdrive.DiscoverSyncRoot("")
			if err != nil {
				return nil, err
			}
		}
		return gdrive.NewSyncStore(r.Name, root)
	})
	RegisterStoreBuilder("onedrive", func(_ context.Context, r config.RemoteConfig, paths config.Paths) (store.Store, error) {
		return onedrive.NewAPIStore(r.Name, onedrive.APIConfig{
			Name:        r.Name,
			Prefix:      r.Prefix,
			AccountType: r.AccountType,
			BaseURL:     strings.TrimSpace(r.Endpoint),
			OAuth: onedrive.OAuthConfig{
				ClientID:    r.ClientID,
				AccountType: r.AccountType,
				TenantID:    r.TenantID,
				Scope:       r.Scope,
				TokenFile:   resolveOAuthTokenFile(r, paths),
			},
		})
	})
	RegisterStoreBuilder("onedrive-sync", func(_ context.Context, r config.RemoteConfig, _ config.Paths) (store.Store, error) {
		root := expandTilde(strings.TrimSpace(r.Path))
		if root == "" {
			var err error
			root, err = onedrive.DiscoverSyncRoot("")
			if err != nil {
				return nil, err
			}
		}
		return onedrive.NewSyncStore(r.Name, root)
	})
	RegisterStoreBuilder("sftp", func(_ context.Context, r config.RemoteConfig, _ config.Paths) (store.Store, error) {
		return sftpstore.New(sftpstore.Config{
			Name:       r.Name,
			Host:       r.Host,
			Port:       r.Port,
			User:       r.User,
			KeyPath:    r.KeyPath,
			RootPath:   r.Path,
			Passphrase: os.Getenv("BAKGUARD_SSH_PASSPHRASE"),
		})
	})
	RegisterStoreBuilder("webdav", func(_ context.Context, r config.RemoteConfig, _ config.Paths) (store.Store, error) {
		password := envOrEmpty(r.PasswordEnv)
		if password == "" && strings.TrimSpace(r.PasswordFile) != "" {
			raw, err := os.ReadFile(expandTilde(r.PasswordFile))
			if err != nil {
				return nil, fmt.Errorf("webdav store: read password_file %q: %w", r.PasswordFile, err)
			}
			password = strings.TrimSpace(string(raw))
		}
		token := envOrEmpty(r.TokenEnv)
		if token == "" && strings.TrimSpace(r.TokenFile) != "" {
			raw, err := os.ReadFile(expandTilde(r.TokenFile))
			if err != nil {
				return nil, fmt.Errorf("webdav store: read token_file %q: %w", r.TokenFile, err)
			}
			token = strings.TrimSpace(string(raw))
		}
		return webdav.New(webdav.Config{
			Name:        r.Name,
			Endpoint:    r.Endpoint,
			Prefix:      r.Prefix,
			Username:    r.Username,
			Password:    password,
			BearerToken: token,
		})
	})
	RegisterStoreBuilder("s3", func(_ context.Context, r config.RemoteConfig, _ config.Paths) (store.Store, error) {
		accessKey := strings.TrimSpace(r.Username)
		if accessKey == "" {
			accessKey = strings.TrimSpace(r.User)
		}
		if accessKey == "" {
			accessKey = strings.TrimSpace(os.Getenv("AWS_ACCESS_KEY_ID"))
		}
		secretKey := envOrEmpty(r.PasswordEnv)
		if secretKey == "" && strings.TrimSpace(r.PasswordFile) != "" {
			raw, err := os.ReadFile(expandTilde(r.PasswordFile))
			if err != nil {
				return nil, fmt.Errorf("s3 store: read password_file %q: %w", r.PasswordFile, err)
			}
			secretKey = strings.TrimSpace(string(raw))
		}
		if secretKey == "" {
			secretKey = os.Getenv("AWS_SECRET_ACCESS_KEY")
		}
		return s3store.New(s3store.Config{
			Name:         r.Name,
			Endpoint:     r.Endpoint,
			Bucket:       r.Bucket,
			Region:       r.Region,
			Prefix:       r.Prefix,
			AccessKey:    accessKey,
			SecretKey:    secretKey,
			SessionToken: os.Getenv("AWS_SESSION_TOKEN"),
		})
	})
	RegisterStoreBuilder("rclone", func(_ context.Context, r config.RemoteConfig, _ config.Paths) (store.Store, error) {
		return rclonestore.New(rclonestore.Config{
			Name:   r.Name,
			Remote: r.RcloneRemote,
			Prefix: r.Prefix,
		})
	})
	RegisterStoreBuilder("server", func(_ context.Context, r config.RemoteConfig, _ config.Paths) (store.Store, error) {
		endpoint := strings.TrimSpace(r.ServerURL)
		if endpoint == "" {
			endpoint = strings.TrimSpace(r.Endpoint)
		}
		token := envOrEmpty(r.TokenEnv)
		if token == "" && strings.TrimSpace(r.TokenFile) != "" {
			raw, err := os.ReadFile(expandTilde(r.TokenFile))
			if err != nil {
				return nil, fmt.Errorf("server store: read token_file %q: %w", r.TokenFile, err)
			}
			token = strings.TrimSpace(string(raw))
		}
		if token == "" {
			token = strings.TrimSpace(os.Getenv("BAKGUARD_SERVER_TOKEN"))
		}
		return serverclient.New(serverclient.Config{
			Name:        r.Name,
			Endpoint:    endpoint,
			BearerToken: token,
			Prefix:      r.Prefix,
		})
	})
}

func envOrEmpty(envName string) string {
	trimmed := strings.TrimSpace(envName)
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

func resolveOAuthTokenFile(r config.RemoteConfig, paths config.Paths) string {
	if tf := expandTilde(r.TokenFile); tf != "" {
		return tf
	}
	return filepath.Join(paths.CredentialsDir, r.Name+".oauth.json")
}

func initCASRepo(
	ctx context.Context,
	st store.Store,
	encrypt bool,
	keyFile string,
	passphraseEnv string,
	defaultKeyName string,
	paths config.Paths,
	sec *secretRegistry,
) (*cas.Repo, string, error) {
	if !encrypt {
		repo, err := cas.InitRepo(ctx, st, cas.InitOptions{Encrypt: false})
		return repo, "", err
	}

	kf := expandTilde(keyFile)
	passEnv := strings.TrimSpace(passphraseEnv)
	if kf != "" && passEnv != "" {
		return nil, "", errors.New("--keyfile and --passphrase-env are mutually exclusive")
	}

	if passEnv != "" {
		pass := os.Getenv(passEnv)
		if pass == "" {
			return nil, "", fmt.Errorf("passphrase environment variable %q is empty or unset", passEnv)
		}
		sec.add(pass)
		repo, err := cas.InitRepo(ctx, st, cas.InitOptions{
			Encrypt:    true,
			Passphrase: pass,
		})
		if err == nil {
			dek := repo.DEK()
			defer clear(dek)
			registerDEKSecrets(sec, dek)
		}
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
		return nil, "", fmt.Errorf("stat keyfile %q: %w", kf, statErr)
	}
	defer clear(dek)
	registerDEKSecrets(sec, dek)

	repo, err := cas.InitRepo(ctx, st, cas.InitOptions{
		Encrypt: true,
		DEK:     dek,
	})
	return repo, kf, err
}

func openCASRepo(
	ctx context.Context,
	st store.Store,
	keyFile string,
	passphraseEnv string,
	sec *secretRegistry,
) (*cas.Repo, error) {
	repoCfg, err := cas.ReadRepoConfig(ctx, st)
	if err != nil {
		return nil, err
	}
	if repoCfg.Encryption.Mode == cas.EncryptionModeNone {
		return cas.OpenRepo(ctx, st, nil)
	}

	// Explicit config takes priority over ambient environment fallbacks.
	if kf := expandTilde(keyFile); kf != "" {
		dek, err := crypto.LoadKeyFile(kf)
		if err != nil {
			return nil, err
		}
		defer clear(dek)
		registerDEKSecrets(sec, dek)
		return cas.OpenRepo(ctx, st, dek)
	}

	if pass := envOrEmpty(passphraseEnv); pass != "" {
		sec.add(pass)
		repo, err := cas.OpenRepoWithPassphrase(ctx, st, pass)
		if err != nil {
			return nil, err
		}
		dek := repo.DEK()
		defer clear(dek)
		registerDEKSecrets(sec, dek)
		return repo, nil
	}

	if kf := expandTilde(os.Getenv("BAKGUARD_KEYFILE")); kf != "" {
		dek, err := crypto.LoadKeyFile(kf)
		if err != nil {
			return nil, err
		}
		defer clear(dek)
		registerDEKSecrets(sec, dek)
		return cas.OpenRepo(ctx, st, dek)
	}

	if pass := os.Getenv("BAKGUARD_PASSPHRASE"); pass != "" && repoCfg.Encryption.KeyWrapParams() != nil {
		sec.add(pass)
		repo, err := cas.OpenRepoWithPassphrase(ctx, st, pass)
		if err != nil {
			return nil, err
		}
		dek := repo.DEK()
		defer clear(dek)
		registerDEKSecrets(sec, dek)
		return repo, nil
	}

	return nil, fmt.Errorf("%w: set key_file, passphrase_env, BAKGUARD_KEYFILE, or BAKGUARD_PASSPHRASE", cas.ErrKeyRequired)
}

func registerDEKSecrets(sec *secretRegistry, dek []byte) {
	if sec == nil || len(dek) == 0 {
		return
	}
	sec.add(
		fmt.Sprintf("%x", dek),
		base64.StdEncoding.EncodeToString(dek),
		base64.RawStdEncoding.EncodeToString(dek),
	)
}

func openLocalVaultAndCatalog(ctx context.Context, app *appContext, withFetcher bool) (*config.Config, config.Paths, *cas.Repo, *catalog.Catalog, *snapshot.Engine, func(), error) {
	cfg, paths, err := app.loadConfigAndPaths()
	if err != nil {
		return nil, config.Paths{}, nil, nil, nil, func() {}, err
	}
	vaultPath := cfg.Local.Path
	if strings.TrimSpace(vaultPath) == "" {
		vaultPath = paths.VaultDir
	}
	st, err := local.New("local", "local", expandTilde(vaultPath))
	if err != nil {
		return nil, paths, nil, nil, nil, func() {}, err
	}
	repo, err := openCASRepo(ctx, st, cfg.Local.KeyFile, cfg.Local.PassphraseEnv, app.secrets)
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
	closeFetcher := func() {}
	if withFetcher {
		eng.BlobFetcher, closeFetcher = makeRemoteBlobFetcher(cfg, paths, cat, app.secrets)
	}
	cleanup := func() {
		closeFetcher()
		_ = cat.Close()
	}
	return cfg, paths, repo, cat, eng, cleanup, nil
}

func openOrInitRemoteRepo(ctx context.Context, r config.RemoteConfig, paths config.Paths, sec *secretRegistry, autoInit bool) (*cas.Repo, error) {
	st, err := BuildStore(ctx, r, paths)
	if err != nil {
		return nil, err
	}
	repo, err := openCASRepo(ctx, st, r.KeyFile, r.PassphraseEnv, sec)
	if err == nil {
		return repo, nil
	}
	if autoInit && errors.Is(err, cas.ErrRepoNotInitialized) {
		initRepo, _, initErr := initCASRepo(ctx, st, r.Encrypt, r.KeyFile, r.PassphraseEnv, r.Name, paths, sec)
		if initErr != nil {
			closeStoreIfCloser(st)
			return nil, fmt.Errorf("auto-init remote %q: %w", r.Name, initErr)
		}
		return initRepo, nil
	}
	closeStoreIfCloser(st)
	return nil, fmt.Errorf("open remote %q: %w", r.Name, err)
}

func closeStoreIfCloser(s store.Store) {
	if s == nil {
		return
	}
	if c, ok := s.(io.Closer); ok {
		_ = c.Close()
	}
}

func remoteTierPriority(storeType string) int {
	switch strings.ToLower(strings.TrimSpace(storeType)) {
	case "server":
		return 0
	case "local", "mount", "sftp", "webdav":
		return 1
	default:
		return 2
	}
}

func makeRemoteBlobFetcher(cfg *config.Config, paths config.Paths, cat *catalog.Catalog, sec *secretRegistry) (func(ctx context.Context, snapshotID, sha256Hex string, dst io.Writer) error, func()) {
	var mu sync.Mutex
	opened := make(map[string]*cas.Repo)

	closeAll := func() {
		mu.Lock()
		defer mu.Unlock()
		for k, repo := range opened {
			if repo != nil {
				closeStoreIfCloser(repo.Store())
			}
			delete(opened, k)
		}
	}

	fetcher := func(ctx context.Context, snapshotID, sha256Hex string, dst io.Writer) error {
		if cfg == nil || len(cfg.Remotes) == 0 {
			return fmt.Errorf("no remotes configured to fetch blob %s", sha256Hex)
		}

		knownRemotes := make(map[string]bool)
		if cat != nil && snapshotID != "" {
			if _, _, rems, err := cat.GetSnapshot(snapshotID); err == nil {
				for _, rn := range rems {
					knownRemotes[rn] = true
				}
			}
		}

		type cand struct {
			cfg   config.RemoteConfig
			idx   int
			tier  int
			known bool
		}
		cands := make([]cand, 0, len(cfg.Remotes))
		for i, r := range cfg.Remotes {
			cands = append(cands, cand{
				cfg:   r,
				idx:   i,
				tier:  remoteTierPriority(r.Type),
				known: knownRemotes[r.Name],
			})
		}
		sort.SliceStable(cands, func(i, j int) bool {
			if cands[i].tier != cands[j].tier {
				return cands[i].tier < cands[j].tier
			}
			if cands[i].known != cands[j].known {
				return cands[i].known
			}
			return cands[i].idx < cands[j].idx
		})

		var repos []syncer.NamedRepo
		var openErrs []error
		for _, c := range cands {
			mu.Lock()
			repo, cached := opened[c.cfg.Name]
			mu.Unlock()
			if !cached {
				var err error
				repo, err = openOrInitRemoteRepo(ctx, c.cfg, paths, sec, false)
				if err != nil {
					openErrs = append(openErrs, err)
					continue
				}
				mu.Lock()
				opened[c.cfg.Name] = repo
				mu.Unlock()
			}
			repos = append(repos, syncer.NamedRepo{Name: c.cfg.Name, Repo: repo})
		}
		if len(repos) == 0 {
			return fmt.Errorf("fetch blob %s from remotes: %w", sha256Hex, errors.Join(openErrs...))
		}
		return syncer.FetchBlobFromRemotes(ctx, snapshotID, sha256Hex, dst, repos)
	}
	return fetcher, closeAll
}
