package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/crypto"
	"github.com/edynasty/bakguard/internal/store/local"
)

const apiVersion = "v1"

// ErrOpaqueMode indicates an indexed operation (search, reindex, gc) was requested
// while the server is running in opaque-relay mode without decryption access.
var ErrOpaqueMode = errors.New("server: operation unavailable in opaque-relay mode without decryption key")

// Server serves the BakGuard HTTP API v1 over a local CAS directory and SQLite FTS5 index.
type Server struct {
	cfg       Config
	store     *local.Store
	repo      *cas.Repo
	catalog   *catalog.Catalog
	tokens    []compiledTokenRule
	indexed   bool
	mode      string
	wirePlain bool
	indexExcl indexExclusion
	handler   http.Handler

	offloadBuilder   OffloadStoreBuilder
	offloadBuilderMu sync.RWMutex
	logger           *log.Logger
	offloadMu        sync.Mutex
	offloadWG        sync.WaitGroup
	stopCtx          context.Context
	stopCancel       context.CancelFunc

	repoMu    sync.RWMutex
	reindexMu sync.RWMutex
	gcMu      sync.Mutex
	closeMu   sync.Mutex
	closed    bool
}

type indexExclusion struct {
	relKeys   map[string]struct{}
	baseNames map[string]struct{}
}

// New initializes a BakGuard Server against cfg.DataDir using zero-migration startup detection.
func New(cfg Config) (*Server, error) {
	cfg.applyDefaults()
	if cfg.DataDir == "" {
		return nil, errors.New("server: data_dir is required")
	}
	if cfg.TLSCertFile != "" || cfg.TLSKeyFile != "" {
		if cfg.TLSCertFile == "" || cfg.TLSKeyFile == "" {
			return nil, errors.New("server: tls_cert_file and tls_key_file must both be set")
		}
	}
	if cfg.RepoKeyFile != "" && cfg.AtRestKeyFile != "" {
		return nil, errors.New("server: repo_keyfile and at_rest_keyfile are mutually exclusive")
	}

	compiledTokens, err := compileTokenRules(cfg.Tokens)
	if err != nil {
		return nil, fmt.Errorf("server: %w", err)
	}

	st, err := local.New("server-data", "local", cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("server: open data_dir: %w", err)
	}

	ctx := context.Background()
	var (
		repo      *cas.Repo
		indexed   bool
		wirePlain bool
		mode      string
	)

	repoCfg, err := cas.ReadRepoConfig(ctx, st)
	switch {
	case errors.Is(err, cas.ErrRepoNotInitialized):
		if cfg.RepoKeyFile != "" {
			return nil, errors.New("server: repo_keyfile cannot be used on an uninitialized directory (initialize a Mode 1 encrypted repository first, or use at_rest_keyfile for Mode 2 at-rest encryption)")
		}
		// Fresh Mode 2 repository: plain wire semantics, optional at-rest encryption.
		if cfg.AtRestKeyFile != "" {
			dek, loadErr := crypto.LoadKeyFile(cfg.AtRestKeyFile)
			if loadErr != nil {
				return nil, fmt.Errorf("server: load at_rest_keyfile: %w", loadErr)
			}
			repo, err = cas.InitRepo(ctx, st, cas.InitOptions{Encrypt: true, DEK: dek})
			clear(dek)
			if err != nil {
				return nil, fmt.Errorf("server: init encrypted-at-rest repo: %w", err)
			}
		} else {
			repo, err = cas.InitRepo(ctx, st, cas.InitOptions{Encrypt: false})
			if err != nil {
				return nil, fmt.Errorf("server: init repo: %w", err)
			}
		}
		indexed = true
		wirePlain = true
		mode = "indexed"

	case err != nil:
		return nil, fmt.Errorf("server: read repo config: %w", err)

	case repoCfg.Encryption.Mode == cas.EncryptionModeNone:
		if cfg.AtRestKeyFile != "" {
			return nil, errors.New("server: cannot enable at_rest_keyfile on an existing unencrypted repository")
		}
		if cfg.RepoKeyFile != "" {
			return nil, errors.New("server: cannot use repo_keyfile on an existing unencrypted repository")
		}
		repo, err = cas.OpenRepo(ctx, st, nil)
		if err != nil {
			return nil, fmt.Errorf("server: open existing unencrypted repo: %w", err)
		}
		indexed = true
		wirePlain = true
		mode = "indexed"

	default:
		// Existing encrypted AIO directory (Mode 1 or restarted Mode 2 at-rest).
		if cfg.RepoKeyFile != "" {
			dek, loadErr := crypto.LoadKeyFile(cfg.RepoKeyFile)
			if loadErr != nil {
				return nil, fmt.Errorf("server: load repo_keyfile: %w", loadErr)
			}
			repo, err = cas.OpenRepo(ctx, st, dek)
			clear(dek)
			if err != nil {
				return nil, fmt.Errorf("server: open encrypted repo with repo_keyfile: %w", err)
			}
			indexed = true
			wirePlain = false
			mode = "indexed"
		} else if cfg.AtRestKeyFile != "" {
			dek, loadErr := crypto.LoadKeyFile(cfg.AtRestKeyFile)
			if loadErr != nil {
				return nil, fmt.Errorf("server: load at_rest_keyfile: %w", loadErr)
			}
			if repoCfg.Encryption.KeyID != "" && crypto.KeyID(dek) != repoCfg.Encryption.KeyID {
				gotID := crypto.KeyID(dek)
				clear(dek)
				return nil, fmt.Errorf("server: at_rest_keyfile key_id %s does not match repository key_id %s: %w", gotID, repoCfg.Encryption.KeyID, cas.ErrKeyMismatch)
			}
			repo, err = cas.OpenRepo(ctx, st, dek)
			clear(dek)
			if err != nil {
				return nil, fmt.Errorf("server: open repo with at_rest_keyfile: %w", err)
			}
			indexed = true
			wirePlain = true
			mode = "indexed"
		} else {
			indexed = false
			wirePlain = false
			mode = "opaque-relay"
		}
	}

	var cat *catalog.Catalog
	if indexed {
		cat, err = catalog.Open(cfg.IndexDB)
		if err != nil {
			return nil, fmt.Errorf("server: open index db: %w", err)
		}
	}

	logOut := cfg.LogOutput
	if logOut == nil {
		logOut = os.Stderr
	}
	offloadBuilder := cfg.OffloadStoreBuilder
	if offloadBuilder == nil {
		offloadBuilder = defaultOffloadStoreBuilder
	}
	stopCtx, stopCancel := context.WithCancel(context.Background())

	srv := &Server{
		cfg:            cfg,
		store:          st,
		repo:           repo,
		catalog:        cat,
		tokens:         compiledTokens,
		indexed:        indexed,
		mode:           mode,
		wirePlain:      wirePlain,
		indexExcl:      computeIndexExclusions(st.Root(), cfg.IndexDB),
		offloadBuilder: offloadBuilder,
		logger:         log.New(logOut, "bakguard-server ", log.LstdFlags|log.LUTC),
		stopCtx:        stopCtx,
		stopCancel:     stopCancel,
	}

	if srv.indexed {
		if _, err := srv.Reindex(ctx); err != nil {
			_ = srv.Close()
			return nil, fmt.Errorf("server: initial reindex: %w", err)
		}
	}

	srv.handler = srv.buildHandler()
	return srv, nil
}

// Handler returns the root http.Handler serving HTTP API v1.
func (s *Server) Handler() http.Handler {
	return s.handler
}

// Config returns a copy of the resolved server configuration.
func (s *Server) Config() Config {
	return s.cfg
}

// Indexed reports whether the server is operating in indexed mode.
func (s *Server) Indexed() bool {
	return s.indexed
}

// Mode returns the server operating mode ("indexed" or "opaque-relay").
func (s *Server) Mode() string {
	return s.mode
}

// Repo returns the opened CAS repository, or nil in opaque-relay mode.
func (s *Server) Repo() *cas.Repo {
	return s.currentRepo()
}

func (s *Server) currentRepo() *cas.Repo {
	s.repoMu.RLock()
	defer s.repoMu.RUnlock()
	return s.repo
}

func (s *Server) setRepo(r *cas.Repo) {
	s.repoMu.Lock()
	defer s.repoMu.Unlock()
	s.repo = r
}

// Catalog returns the server SQLite FTS5 catalog, or nil in opaque-relay mode.
func (s *Server) Catalog() *catalog.Catalog {
	return s.catalog
}

// SetOffloadStoreBuilder overrides the store constructor used for server-to-cloud offload targets.
func (s *Server) SetOffloadStoreBuilder(fn OffloadStoreBuilder) {
	s.offloadBuilderMu.Lock()
	defer s.offloadBuilderMu.Unlock()
	if fn == nil {
		s.offloadBuilder = defaultOffloadStoreBuilder
		return
	}
	s.offloadBuilder = fn
}

// Close stops background offload workers and closes the server's SQLite index database cleanly.
func (s *Server) Close() error {
	s.closeMu.Lock()
	if s.closed {
		s.closeMu.Unlock()
		s.offloadWG.Wait()
		return nil
	}
	s.closed = true
	if s.stopCancel != nil {
		s.stopCancel()
	}
	s.closeMu.Unlock()

	s.offloadWG.Wait()

	if s.catalog != nil {
		return s.catalog.Close()
	}
	return nil
}

func (s *Server) isWireToAtRestTranslated() bool {
	r := s.currentRepo()
	return s.wirePlain && r != nil && r.Encrypted()
}

func resolveRealPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	dir := filepath.Dir(abs)
	if realDir, err := filepath.EvalSymlinks(dir); err == nil {
		return filepath.Join(realDir, filepath.Base(abs))
	}
	return abs
}

func computeIndexExclusions(dataRoot, indexDB string) indexExclusion {
	excl := indexExclusion{
		relKeys:   make(map[string]struct{}),
		baseNames: make(map[string]struct{}),
	}
	if strings.TrimSpace(indexDB) == "" || indexDB == ":memory:" || strings.HasPrefix(indexDB, "file:") {
		return excl
	}

	addSidecars := func(m map[string]struct{}, name string) {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			m[name+suffix] = struct{}{}
		}
	}

	type rootDBPair struct {
		root string
		db   string
	}
	absRoot, absErr := filepath.Abs(dataRoot)
	absDB, dbErr := filepath.Abs(indexDB)
	pairs := []rootDBPair{
		{root: resolveRealPath(dataRoot), db: resolveRealPath(indexDB)},
	}
	if absErr == nil && dbErr == nil {
		pairs = append(pairs, rootDBPair{root: absRoot, db: absDB})
	}

	insideDataDir := false
	for _, p := range pairs {
		rel, err := filepath.Rel(p.root, p.db)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		insideDataDir = true
		addSidecars(excl.relKeys, filepath.ToSlash(rel))
	}
	if insideDataDir {
		addSidecars(excl.baseNames, filepath.Base(absDB))
	}
	return excl
}

func (s *Server) isInternalIndexKey(key string) bool {
	if _, ok := s.indexExcl.relKeys[key]; ok {
		return true
	}
	if _, ok := s.indexExcl.baseNames[path.Base(key)]; ok {
		return true
	}
	return false
}
