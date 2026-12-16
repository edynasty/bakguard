package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/crypto"
	"github.com/edynasty/bakguard/internal/server/ui"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/store"
)

const (
	maxJSONBodyBytes     int64 = 32 << 20 // 32 MiB for manifests/repo configs
	streamHeaderSentFlag       = "X-Bakguard-Streamed"
)

var errDecompressedTooLarge = errors.New("decompressed blob exceeds max_file_size")

type limitedSinkWriter struct {
	dst       io.Writer
	remaining int64
}

func (l *limitedSinkWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > l.remaining {
		return 0, errDecompressedTooLarge
	}
	l.remaining -= int64(len(p))
	if l.dst == nil {
		return len(p), nil
	}
	return l.dst.Write(p)
}

// StatsResponse describes the JSON payload returned by GET /api/v1/stats.
type StatsResponse struct {
	Indexed          bool                         `json:"indexed"`
	Mode             string                       `json:"mode"`
	SnapshotCount    int64                        `json:"snapshot_count"`
	TotalLogicalSize int64                        `json:"total_logical_size"`
	TotalFileCount   int64                        `json:"total_file_count"`
	UniqueBlobCount  int64                        `json:"unique_blob_count"`
	UniqueBlobSize   int64                        `json:"unique_blob_size"`
	BlobDiskSize     int64                        `json:"blob_disk_size"`
	DedupRatio       float64                      `json:"dedup_ratio"`
	ByClass          map[cas.RetentionClass]int64 `json:"by_class,omitempty"`
}

func (s *Server) buildHandler() http.Handler {
	apiMux := http.NewServeMux()

	apiMux.HandleFunc("GET /api/v1/repo", s.requireScope(ScopeRead, s.handleGetRepo))
	apiMux.HandleFunc("HEAD /api/v1/repo", s.requireScope(ScopeRead, s.handleHeadRepo))
	apiMux.HandleFunc("PUT /api/v1/repo", s.requireScope(ScopeAdmin, s.handlePutRepo))
	apiMux.HandleFunc("DELETE /api/v1/repo", s.requireScope(ScopeAdmin, s.handleDeleteRepo))

	apiMux.HandleFunc("GET /api/v1/blobs", s.requireScope(ScopeRead, s.handleListBlobs))
	apiMux.HandleFunc("HEAD /api/v1/blobs/{sha256...}", s.requireScope(ScopeRead, s.handleHeadBlob))
	apiMux.HandleFunc("GET /api/v1/blobs/{sha256...}", s.requireScope(ScopeRead, s.handleGetBlob))
	apiMux.HandleFunc("PUT /api/v1/blobs/{sha256...}", s.requireScope(ScopeWrite, s.handlePutBlob))
	apiMux.HandleFunc("DELETE /api/v1/blobs/{sha256...}", s.requireScope(ScopeAdmin, s.handleDeleteBlob))

	apiMux.HandleFunc("GET /api/v1/snapshots", s.requireScope(ScopeRead, s.handleListSnapshots))
	apiMux.HandleFunc("POST /api/v1/snapshots", s.requireScope(ScopeWrite, s.handlePostSnapshot))
	apiMux.HandleFunc("GET /api/v1/snapshots/{id}", s.requireScope(ScopeRead, s.handleGetSnapshot))
	apiMux.HandleFunc("DELETE /api/v1/snapshots/{id}", s.requireScope(ScopeWrite, s.handleDeleteSnapshot))

	apiMux.HandleFunc("GET /api/v1/manifests", s.requireScope(ScopeRead, s.handleListManifests))
	apiMux.HandleFunc("HEAD /api/v1/manifests/{host}/{id}", s.requireScope(ScopeRead, s.handleHeadManifest))
	apiMux.HandleFunc("GET /api/v1/manifests/{host}/{id}", s.requireScope(ScopeRead, s.handleGetManifest))
	apiMux.HandleFunc("PUT /api/v1/manifests/{host}/{id}", s.requireScope(ScopeWrite, s.handlePutManifest))
	apiMux.HandleFunc("DELETE /api/v1/manifests/{host}/{id}", s.requireScope(ScopeWrite, s.handleDeleteManifest))

	apiMux.HandleFunc("GET /api/v1/objects", s.requireScope(ScopeRead, s.handleListObjects))
	apiMux.HandleFunc("HEAD /api/v1/objects/{key...}", s.requireScope(ScopeRead, s.handleHeadObject))
	apiMux.HandleFunc("GET /api/v1/objects/{key...}", s.requireScope(ScopeRead, s.handleGetObject))
	apiMux.HandleFunc("PUT /api/v1/objects/{key...}", s.requireScope(ScopeWrite, s.handlePutObject))
	apiMux.HandleFunc("DELETE /api/v1/objects/{key...}", s.requireScope(ScopeWrite, s.handleDeleteObject))

	apiMux.HandleFunc("GET /api/v1/stats", s.requireScope(ScopeRead, s.handleStats))
	apiMux.HandleFunc("POST /api/v1/gc", s.requireScope(ScopeAdmin, s.handleGC))
	apiMux.HandleFunc("POST /api/v1/admin/reindex", s.requireScope(ScopeAdmin, s.handleReindex))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/", "/index.html":
			serveUIAsset(w, r, "index.html", "text/html; charset=utf-8", true)
			return
		case "/favicon.ico":
			serveFavicon(w, r)
			return
		case "/assets/app.css":
			serveUIAsset(w, r, "app.css", "text/css; charset=utf-8", false)
			return
		case "/assets/app.js":
			serveUIAsset(w, r, "app.js", "application/javascript; charset=utf-8", false)
			return
		case "/api/v1/health":
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			s.handleHealth(w, r)
			return
		}

		rule, ok := s.authenticateRequest(r)
		if !ok {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		apiMux.ServeHTTP(w, r.WithContext(withAuthRule(r.Context(), rule)))
	})
}

const serverFaviconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#1455b0"/><path d="M16 6.5L8.5 9.8v5.8c0 4.9 3.2 8.7 7.5 10 4.3-1.3 7.5-5.1 7.5-10V9.8L16 6.5z" fill="none" stroke="#ffffff" stroke-width="2" stroke-linejoin="round"/><path d="M12.5 15.8l2.4 2.4 4.8-4.8" fill="none" stroke="#ffffff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`

func serveFavicon(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	data := []byte(serverFaviconSVG)
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

func serveUIAsset(w http.ResponseWriter, r *http.Request, name, contentType string, isHTML bool) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	data, err := ui.Assets.ReadFile(name)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "asset not found")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
	if isHTML {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; img-src 'self' data:; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

func (s *Server) requireScope(scope string, next func(http.ResponseWriter, *http.Request, *compiledTokenRule)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rule, err := authRuleFromContext(r.Context())
		if err != nil {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if !rule.allowsScope(scope) {
			writeJSONError(w, http.StatusForbidden, "insufficient token scope")
			return
		}
		next(w, r, rule)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	payload := map[string]any{
		"status":  "ok",
		"indexed": s.indexed,
		"mode":    s.mode,
		"version": apiVersion,
	}
	if r.Method == http.MethodHead {
		raw, _ := json.Marshal(payload)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)+1))
		w.WriteHeader(http.StatusOK)
		return
	}
	writeJSONResponse(w, http.StatusOK, payload)
}

func (s *Server) handleHeadRepo(w http.ResponseWriter, r *http.Request, _ *compiledTokenRule) {
	ctx := r.Context()
	info, err := s.store.Stat(ctx, cas.RepoConfigKey)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	w.Header().Set("Last-Modified", info.ModTime.UTC().Format(http.TimeFormat))
	if s.isWireToAtRestTranslated() {
		wireBytes, err := s.wireRepoJSONBytes()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "encode repo config")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(wireBytes)))
		w.WriteHeader(http.StatusOK)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size, 10))
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleGetRepo(w http.ResponseWriter, r *http.Request, _ *compiledTokenRule) {
	ctx := r.Context()
	if s.isWireToAtRestTranslated() {
		info, err := s.store.Stat(ctx, cas.RepoConfigKey)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		wireBytes, err := s.wireRepoJSONBytes()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "encode repo config")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(wireBytes)))
		w.Header().Set("Last-Modified", info.ModTime.UTC().Format(http.TimeFormat))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(wireBytes)
		return
	}

	info, err := s.store.Stat(ctx, cas.RepoConfigKey)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	rc, err := s.store.Get(ctx, cas.RepoConfigKey)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	defer func() { _ = rc.Close() }()

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size, 10))
	w.Header().Set("Last-Modified", info.ModTime.UTC().Format(http.TimeFormat))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}

func (s *Server) wireRepoJSONBytes() ([]byte, error) {
	cfg := s.currentRepo().Config()
	cfg.Encryption = cas.EncryptionMeta{Mode: cas.EncryptionModeNone}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

func (s *Server) handlePutRepo(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	if rule.rule.HostPrefix != "" {
		writeJSONError(w, http.StatusForbidden, "host-scoped tokens cannot modify repository configuration")
		return
	}
	ctx := r.Context()
	raw, err := readBoundedBody(w, r, maxJSONBodyBytes)
	if err != nil {
		writeBodyReadError(w, err)
		return
	}

	var incoming cas.RepoConfig
	if err := json.Unmarshal(raw, &incoming); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid repo.json payload")
		return
	}
	if incoming.SchemaVersion != cas.SchemaVersion {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("unsupported schema_version %d (want %d)", incoming.SchemaVersion, cas.SchemaVersion))
		return
	}
	if strings.TrimSpace(incoming.RepoID) == "" {
		writeJSONError(w, http.StatusBadRequest, "repo_id is required")
		return
	}
	if incoming.Encryption.Mode == "" {
		incoming.Encryption.Mode = cas.EncryptionModeNone
	}

	toWrite := incoming
	existing, readErr := cas.ReadRepoConfig(ctx, s.store)
	switch {
	case readErr == nil:
		if s.isWireToAtRestTranslated() {
			if incoming.Encryption.Mode != cas.EncryptionModeNone ||
				incoming.Encryption.KeyID != "" ||
				incoming.Encryption.KDF != "" ||
				incoming.Encryption.SaltB64 != "" ||
				incoming.Encryption.WrappedDEKB64 != "" ||
				incoming.Encryption.Time != 0 ||
				incoming.Encryption.MemoryKB != 0 ||
				incoming.Encryption.Threads != 0 {
				writeJSONError(w, http.StatusConflict, "cannot modify repository encryption settings")
				return
			}
			toWrite.Encryption = existing.Encryption
		} else {
			existingEnc := existing.Encryption
			if existingEnc.Mode == "" {
				existingEnc.Mode = cas.EncryptionModeNone
			}
			if incoming.Encryption != existingEnc {
				writeJSONError(w, http.StatusConflict, "cannot modify encryption settings on an initialized repository")
				return
			}
		}
	case !errors.Is(readErr, cas.ErrRepoNotInitialized):
		writeJSONError(w, http.StatusInternalServerError, "read existing repo config")
		return
	}

	encoded, err := json.MarshalIndent(toWrite, "", "  ")
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "encode repo config")
		return
	}
	encoded = append(encoded, '\n')
	if err := s.store.Put(ctx, cas.RepoConfigKey, bytes.NewReader(encoded), int64(len(encoded))); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "store repo config")
		return
	}
	if cur := s.currentRepo(); cur != nil {
		dek := cur.DEK()
		reopened, openErr := cas.OpenRepo(ctx, s.store, dek)
		clear(dek)
		if openErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "reload repo config")
			return
		}
		s.setRepo(reopened)
	}
	writeJSONResponse(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleDeleteRepo(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	if rule.rule.HostPrefix != "" {
		writeJSONError(w, http.StatusForbidden, "host-scoped tokens cannot delete repository configuration")
		return
	}
	if _, err := s.store.Stat(r.Context(), cas.RepoConfigKey); err == nil {
		writeJSONError(w, http.StatusForbidden, "cannot delete initialized repository repo.json")
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		writeStoreError(w, err)
		return
	}
	writeJSONError(w, http.StatusNotFound, "repo.json not found")
}

func (s *Server) handleListBlobs(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	prefix := strings.TrimSpace(r.URL.Query().Get("prefix"))
	if err := store.ValidatePrefix(prefix); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid prefix")
		return
	}

	translated := s.isWireToAtRestTranslated()
	if rule.rule.HostPrefix != "" {
		if !s.indexed || s.catalog == nil {
			writeJSONError(w, http.StatusForbidden, "host_prefix cannot isolate blobs in opaque-relay mode")
			return
		}
		allowed, err := s.catalog.AllowedBlobsForHostPrefix(rule.rule.HostPrefix)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "lookup allowed blobs")
			return
		}
		out := make([]store.ObjectInfo, 0, len(allowed))
		for sha := range allowed {
			blobKey, err := cas.BlobKey(sha)
			if err != nil {
				continue
			}
			if prefix != "" && !strings.HasPrefix(blobKey, prefix) {
				continue
			}
			info, err := s.store.Stat(r.Context(), blobKey)
			if err != nil {
				continue
			}
			if translated {
				info.Size = -1
			}
			out = append(out, info)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
		writeJSONResponse(w, http.StatusOK, map[string]any{"objects": out})
		return
	}

	items, err := s.store.List(r.Context(), "blobs/sha256/")
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "list blobs")
		return
	}
	out := make([]store.ObjectInfo, 0, len(items))
	for _, it := range items {
		if !isCanonicalCASBlobKey(it.Key) {
			continue
		}
		if prefix != "" && !strings.HasPrefix(it.Key, prefix) {
			continue
		}
		if translated {
			it.Size = -1
		}
		out = append(out, it)
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"objects": out})
}

func (s *Server) handleHeadBlob(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	shaHex := r.PathValue("sha256")
	blobKey, err := cas.BlobKey(shaHex)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid blob sha256")
		return
	}
	if rule.rule.HostPrefix != "" {
		if !s.indexed || s.catalog == nil {
			writeJSONError(w, http.StatusForbidden, "host_prefix cannot isolate blobs in opaque-relay mode")
			return
		}
		allowed, err := s.catalog.HasBlobForHostPrefix(shaHex, rule.rule.HostPrefix)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "check blob access")
			return
		}
		if !allowed {
			writeJSONError(w, http.StatusNotFound, "not found")
			return
		}
	}
	info, err := s.store.Stat(r.Context(), blobKey)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	w.Header().Set("Last-Modified", info.ModTime.UTC().Format(http.TimeFormat))
	if s.isWireToAtRestTranslated() {
		w.Header().Set(streamHeaderSentFlag, "true")
	} else {
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size, 10))
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleGetBlob(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	ctx := r.Context()
	shaHex := r.PathValue("sha256")
	blobKey, err := cas.BlobKey(shaHex)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid blob sha256")
		return
	}
	if rule.rule.HostPrefix != "" {
		if !s.indexed || s.catalog == nil {
			writeJSONError(w, http.StatusForbidden, "host_prefix cannot isolate blobs in opaque-relay mode")
			return
		}
		allowed, err := s.catalog.HasBlobForHostPrefix(shaHex, rule.rule.HostPrefix)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "check blob access")
			return
		}
		if !allowed {
			if _, statErr := s.store.Stat(ctx, blobKey); statErr == nil {
				writeJSONError(w, http.StatusForbidden, "token host_prefix forbids access to blob")
			} else {
				writeStoreError(w, statErr)
			}
			return
		}
	}

	info, err := s.store.Stat(ctx, blobKey)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	rc, err := s.store.Get(ctx, blobKey)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	defer func() { _ = rc.Close() }()

	if !s.isWireToAtRestTranslated() {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size, 10))
		w.Header().Set("Last-Modified", info.ModTime.UTC().Format(http.TimeFormat))
		w.WriteHeader(http.StatusOK)
		if _, copyErr := io.Copy(w, rc); copyErr != nil {
			panic(http.ErrAbortHandler)
		}
		return
	}

	dek := s.currentRepo().DEK()
	defer clear(dek)

	pr, pw := io.Pipe()
	decErrCh := make(chan error, 1)
	go func() {
		_, decErr := crypto.DecodeStream(pw, rc, crypto.DecodeOptions{
			DEK:       dek,
			ObjectKey: blobKey,
		})
		if decErr != nil {
			_ = pw.CloseWithError(decErr)
		} else {
			_ = pw.Close()
		}
		decErrCh <- decErr
	}()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Last-Modified", info.ModTime.UTC().Format(http.TimeFormat))
	w.Header().Set(streamHeaderSentFlag, "true")
	w.WriteHeader(http.StatusOK)

	_, encErr := crypto.EncodeStream(w, pr, crypto.EncodeOptions{
		Compress: true,
		Encrypt:  false,
	})
	if encErr != nil {
		_ = pr.CloseWithError(encErr)
	} else {
		_ = pr.Close()
	}
	decErr := <-decErrCh
	if encErr != nil || decErr != nil {
		panic(http.ErrAbortHandler)
	}
}

func (s *Server) handlePutBlob(w http.ResponseWriter, r *http.Request, _ *compiledTokenRule) {
	ctx := r.Context()
	shaHex := r.PathValue("sha256")
	blobKey, err := cas.BlobKey(shaHex)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid blob sha256")
		return
	}

	maxEncoded := maxEncodedUploadBytes(s.cfg.MaxFileSize)
	limitedBody := http.MaxBytesReader(w, r.Body, maxEncoded)

	// Opaque-relay mode: store client-encrypted bytes verbatim within MaxBytesReader bound.
	if !s.indexed {
		tmp, cleanup, err := createTempFile("bakguard-srv-opaque-*")
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "allocate temp storage")
			return
		}
		defer cleanup()

		n, err := io.Copy(tmp, limitedBody)
		if err != nil {
			writeBodyReadError(w, err)
			return
		}
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "rewind blob")
			return
		}
		if err := s.store.Put(ctx, blobKey, tmp, n); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "store blob")
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{"sha256": shaHex, "size": n})
		return
	}

	// Mode 2 with at_rest_keyfile: stream verify plain zstd BKG1 and encrypt at rest.
	repo := s.currentRepo()
	if s.isWireToAtRestTranslated() {
		encTmp, cleanupEnc, err := createTempFile("bakguard-srv-enc-*")
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "allocate temp storage")
			return
		}
		defer cleanupEnc()

		dek := repo.DEK()
		defer clear(dek)

		pr, pw := io.Pipe()
		encodeCh := make(chan error, 1)
		var encStats crypto.StreamStats
		go func() {
			var encErr error
			encStats, encErr = crypto.EncodeStream(encTmp, pr, crypto.EncodeOptions{
				Compress:  true,
				Encrypt:   true,
				DEK:       dek,
				ObjectKey: blobKey,
			})
			if encErr != nil {
				_ = pr.CloseWithError(encErr)
			}
			encodeCh <- encErr
		}()

		sink := &limitedSinkWriter{dst: pw, remaining: s.cfg.MaxFileSize}
		decStats, decErr := crypto.DecodeStream(sink, limitedBody, crypto.DecodeOptions{})
		if decErr != nil {
			_ = pw.CloseWithError(decErr)
			<-encodeCh
			writeBlobDecodeError(w, decErr)
			return
		}
		_ = pw.Close()
		if encErr := <-encodeCh; encErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "encrypt blob at rest")
			return
		}

		if decStats.PlainSHA256 != shaHex || encStats.PlainSHA256 != shaHex {
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("sha256 mismatch: decoded %s, expected %s", decStats.PlainSHA256, shaHex))
			return
		}
		if _, err := encTmp.Seek(0, io.SeekStart); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "rewind encrypted blob")
			return
		}
		if err := s.store.Put(ctx, blobKey, encTmp, encStats.EncodedSize); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "store blob")
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{"sha256": shaHex, "size": encStats.EncodedSize})
		return
	}

	// Mode 2 plain (wirePlain=true) or Mode 1 indexed (wirePlain=false): spool, verify, and store.
	encTmp, cleanup, err := createTempFile("bakguard-srv-blob-*")
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "allocate temp storage")
		return
	}
	defer cleanup()

	var decodeOpts crypto.DecodeOptions
	if !s.wirePlain && repo != nil && repo.Encrypted() {
		dek := repo.DEK()
		defer clear(dek)
		decodeOpts = crypto.DecodeOptions{
			DEK:       dek,
			ObjectKey: blobKey,
		}
	}

	tee := io.TeeReader(limitedBody, encTmp)
	sink := &limitedSinkWriter{remaining: s.cfg.MaxFileSize}
	stats, decErr := crypto.DecodeStream(sink, tee, decodeOpts)
	if decErr != nil {
		writeBlobDecodeError(w, decErr)
		return
	}
	if stats.PlainSHA256 != shaHex {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("sha256 mismatch: decoded %s, expected %s", stats.PlainSHA256, shaHex))
		return
	}

	info, err := encTmp.Stat()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "stat spooled blob")
		return
	}
	if _, err := encTmp.Seek(0, io.SeekStart); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "rewind blob")
		return
	}
	if err := s.store.Put(ctx, blobKey, encTmp, info.Size()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "store blob")
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"sha256": shaHex, "size": info.Size()})
}

func (s *Server) handleDeleteBlob(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	if rule.rule.HostPrefix != "" {
		writeJSONError(w, http.StatusForbidden, "host-scoped tokens cannot delete blobs")
		return
	}
	shaHex := r.PathValue("sha256")
	blobKey, err := cas.BlobKey(shaHex)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid blob sha256")
		return
	}
	if err := s.store.Delete(r.Context(), blobKey); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]string{"deleted": shaHex})
}

func (s *Server) handleListSnapshots(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	if !s.indexed || s.catalog == nil {
		writeJSONError(w, http.StatusConflict, ErrOpaqueMode.Error())
		return
	}

	q, err := parseFindQuery(r)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	if q.HostID != "" && !rule.allowsHost(q.HostID) {
		writeJSONResponse(w, http.StatusOK, map[string]any{"snapshots": []catalog.SnapshotSummary{}})
		return
	}
	q.HostPrefix = rule.rule.HostPrefix

	results, err := s.catalog.Find(q)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "query snapshots")
		return
	}

	filtered := make([]catalog.SnapshotSummary, 0, len(results))
	for _, sum := range results {
		if rule.allowsHost(sum.HostID) {
			filtered = append(filtered, sum)
		}
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"snapshots": filtered})
}

func (s *Server) handlePostSnapshot(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	repo := s.currentRepo()
	if !s.indexed || repo == nil || s.catalog == nil {
		writeJSONError(w, http.StatusConflict, ErrOpaqueMode.Error())
		return
	}

	raw, err := readBoundedBody(w, r, maxJSONBodyBytes)
	if err != nil {
		writeBodyReadError(w, err)
		return
	}

	m, err := decodeManifestObjectJSON(raw)
	if err != nil {
		writeManifestValidationError(w, err)
		return
	}
	if err := validateManifestMatch(&m, "", "", rule); err != nil {
		writeManifestValidationError(w, err)
		return
	}

	s.reindexMu.Lock()
	defer s.reindexMu.Unlock()

	if status, msg := s.checkSnapshotOwnership(m.SnapshotID, m.HostID, rule); status != 0 {
		writeJSONError(w, status, msg)
		return
	}

	ctx := r.Context()
	if err := repo.PutManifest(ctx, &m); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "store manifest")
		return
	}
	if err := s.catalog.UpsertSnapshot(&m, true); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "index snapshot")
		return
	}
	writeJSONResponse(w, http.StatusCreated, m)
}

func (s *Server) handleGetSnapshot(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	if !s.indexed || s.catalog == nil {
		writeJSONError(w, http.StatusConflict, ErrOpaqueMode.Error())
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "snapshot id is required")
		return
	}
	m, _, _, err := s.catalog.GetSnapshot(id)
	if err != nil {
		if errors.Is(err, catalog.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "snapshot not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "load snapshot")
		return
	}
	if !rule.allowsHost(m.HostID) {
		writeJSONError(w, http.StatusForbidden, "token host_prefix forbids access to snapshot")
		return
	}
	writeJSONResponse(w, http.StatusOK, m)
}

func (s *Server) handleDeleteSnapshot(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	repo := s.currentRepo()
	if !s.indexed || repo == nil || s.catalog == nil {
		writeJSONError(w, http.StatusConflict, ErrOpaqueMode.Error())
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "snapshot id is required")
		return
	}

	s.reindexMu.Lock()
	defer s.reindexMu.Unlock()

	m, _, _, err := s.catalog.GetSnapshot(id)
	if err != nil {
		if errors.Is(err, catalog.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "snapshot not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "lookup snapshot")
		return
	}
	if !rule.allowsHost(m.HostID) {
		writeJSONError(w, http.StatusForbidden, "token host_prefix forbids deleting snapshot")
		return
	}
	if err := repo.DeleteManifest(r.Context(), m.HostID, m.SnapshotID); err != nil && !errors.Is(err, store.ErrNotFound) {
		writeJSONError(w, http.StatusInternalServerError, "delete manifest")
		return
	}
	if err := s.catalog.DeleteSnapshot(m.SnapshotID); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "delete snapshot index")
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]string{"deleted": m.SnapshotID})
}

func (s *Server) handleListManifests(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	prefix := strings.TrimSpace(r.URL.Query().Get("prefix"))
	if err := store.ValidatePrefix(prefix); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid prefix")
		return
	}
	items, err := s.store.List(r.Context(), "manifests/")
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "list manifests")
		return
	}
	out := make([]store.ObjectInfo, 0, len(items))
	translated := s.isWireToAtRestTranslated()
	for _, it := range items {
		host, _, ok := parseManifestObjectKey(it.Key)
		if !ok {
			continue
		}
		if !rule.allowsHost(host) {
			continue
		}
		if prefix != "" && !strings.HasPrefix(it.Key, prefix) {
			continue
		}
		if translated {
			it.Size = -1
		}
		out = append(out, it)
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"objects": out})
}

func (s *Server) handleHeadManifest(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	host := r.PathValue("host")
	id := r.PathValue("id")
	key, err := cas.ManifestKey(host, id)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !rule.allowsHost(host) {
		writeJSONError(w, http.StatusForbidden, "token host_prefix forbids access to host")
		return
	}
	info, err := s.store.Stat(r.Context(), key)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	w.Header().Set("Last-Modified", info.ModTime.UTC().Format(http.TimeFormat))
	if s.isWireToAtRestTranslated() {
		w.Header().Set(streamHeaderSentFlag, "true")
	} else {
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size, 10))
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleGetManifest(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	ctx := r.Context()
	host := r.PathValue("host")
	id := r.PathValue("id")
	key, err := cas.ManifestKey(host, id)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !rule.allowsHost(host) {
		writeJSONError(w, http.StatusForbidden, "token host_prefix forbids access to host")
		return
	}

	if s.isWireToAtRestTranslated() {
		info, err := s.store.Stat(ctx, key)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		m, err := s.currentRepo().GetManifestByKey(ctx, key)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		plainJSON, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "encode manifest")
			return
		}
		plainJSON = append(plainJSON, '\n')
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(plainJSON)))
		w.Header().Set("Last-Modified", info.ModTime.UTC().Format(http.TimeFormat))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(plainJSON)
		return
	}

	info, err := s.store.Stat(ctx, key)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	rc, err := s.store.Get(ctx, key)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	defer func() { _ = rc.Close() }()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size, 10))
	w.Header().Set("Last-Modified", info.ModTime.UTC().Format(http.TimeFormat))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}

func (s *Server) handlePutManifest(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	ctx := r.Context()
	host := r.PathValue("host")
	id := r.PathValue("id")
	key, err := cas.ManifestKey(host, id)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !rule.allowsHost(host) {
		writeJSONError(w, http.StatusForbidden, "token host_prefix forbids target host")
		return
	}

	raw, err := readBoundedBody(w, r, maxJSONBodyBytes)
	if err != nil {
		writeBodyReadError(w, err)
		return
	}

	// Opaque-relay mode: store encrypted manifest bytes untouched.
	if !s.indexed {
		if err := s.store.Put(ctx, key, bytes.NewReader(raw), int64(len(raw))); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "store manifest")
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]string{"status": "ok", "key": key})
		return
	}

	repo := s.currentRepo()
	if repo == nil || s.catalog == nil {
		writeJSONError(w, http.StatusInternalServerError, "server repository unavailable")
		return
	}

	// Mode 1 indexed: decrypt with repo DEK (bounded by maxJSONBodyBytes), validate, store verbatim, and index.
	if !s.wirePlain && repo.Encrypted() {
		dek := repo.DEK()
		defer clear(dek)

		var plainBuf bytes.Buffer
		limitedPlain := &limitedSinkWriter{dst: &plainBuf, remaining: maxJSONBodyBytes}
		if _, err := crypto.DecodeStream(limitedPlain, bytes.NewReader(raw), crypto.DecodeOptions{
			DEK:       dek,
			ObjectKey: key,
		}); err != nil {
			if errors.Is(err, errDecompressedTooLarge) {
				writeJSONError(w, http.StatusRequestEntityTooLarge, "decompressed manifest exceeds maximum size")
				return
			}
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("decrypt manifest: %v", err))
			return
		}
		m, err := decodeManifestObjectJSON(plainBuf.Bytes())
		if err != nil {
			writeManifestValidationError(w, err)
			return
		}
		if err := validateManifestMatch(&m, host, id, rule); err != nil {
			writeManifestValidationError(w, err)
			return
		}

		s.reindexMu.Lock()
		defer s.reindexMu.Unlock()

		if status, msg := s.checkSnapshotOwnership(m.SnapshotID, m.HostID, rule); status != 0 {
			writeJSONError(w, status, msg)
			return
		}
		if err := s.store.Put(ctx, key, bytes.NewReader(raw), int64(len(raw))); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "store manifest")
			return
		}
		if err := s.catalog.UpsertSnapshot(&m, true); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "index manifest")
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]string{"status": "ok", "key": key})
		return
	}

	// Mode 2 (plain or at-rest encrypted): ALWAYS require valid ManifestV1 JSON object.
	m, err := decodeManifestObjectJSON(raw)
	if err != nil {
		writeManifestValidationError(w, err)
		return
	}
	if err := validateManifestMatch(&m, host, id, rule); err != nil {
		writeManifestValidationError(w, err)
		return
	}

	s.reindexMu.Lock()
	defer s.reindexMu.Unlock()

	if status, msg := s.checkSnapshotOwnership(m.SnapshotID, m.HostID, rule); status != 0 {
		writeJSONError(w, status, msg)
		return
	}
	if err := repo.PutManifest(ctx, &m); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "store manifest")
		return
	}
	if err := s.catalog.UpsertSnapshot(&m, true); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "index manifest")
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]string{"status": "ok", "key": key})
}

func (s *Server) handleDeleteManifest(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	host := r.PathValue("host")
	id := r.PathValue("id")
	key, err := cas.ManifestKey(host, id)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !rule.allowsHost(host) {
		writeJSONError(w, http.StatusForbidden, "token host_prefix forbids deleting host manifest")
		return
	}

	if s.indexed && s.catalog != nil {
		s.reindexMu.Lock()
		defer s.reindexMu.Unlock()

		if status, msg := s.checkSnapshotOwnership(id, host, rule); status != 0 {
			writeJSONError(w, status, msg)
			return
		}
	}

	if err := s.store.Delete(r.Context(), key); err != nil {
		writeStoreError(w, err)
		return
	}
	if s.indexed && s.catalog != nil {
		_ = s.catalog.DeleteSnapshot(id)
	}
	writeJSONResponse(w, http.StatusOK, map[string]string{"deleted": key})
}

func (s *Server) handleListObjects(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	prefix := strings.TrimSpace(r.URL.Query().Get("prefix"))
	if err := store.ValidatePrefix(prefix); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid prefix")
		return
	}
	nsPrefix := ""
	if rule.rule.HostPrefix != "" {
		nsPrefix = strings.TrimSuffix(rule.rule.HostPrefix, "/") + "/"
		if prefix != "" && !strings.HasPrefix(prefix, nsPrefix) {
			writeJSONError(w, http.StatusForbidden, "token host_prefix forbids listing requested prefix")
			return
		}
	}

	items, err := s.store.List(r.Context(), prefix)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "list objects")
		return
	}
	out := make([]store.ObjectInfo, 0, len(items))
	for _, it := range items {
		if s.isReservedObjectKey(it.Key) {
			continue
		}
		if nsPrefix != "" && !strings.HasPrefix(it.Key, nsPrefix) {
			continue
		}
		out = append(out, it)
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"objects": out})
}

func (s *Server) handleHeadObject(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	key, ok := s.validateObjectRouteKey(w, r.PathValue("key"), rule)
	if !ok {
		return
	}
	info, err := s.store.Stat(r.Context(), key)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size, 10))
	w.Header().Set("Last-Modified", info.ModTime.UTC().Format(http.TimeFormat))
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleGetObject(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	ctx := r.Context()
	key, ok := s.validateObjectRouteKey(w, r.PathValue("key"), rule)
	if !ok {
		return
	}
	info, err := s.store.Stat(ctx, key)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	rc, err := s.store.Get(ctx, key)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	defer func() { _ = rc.Close() }()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size, 10))
	w.Header().Set("Last-Modified", info.ModTime.UTC().Format(http.TimeFormat))
	w.WriteHeader(http.StatusOK)
	if _, copyErr := io.Copy(w, rc); copyErr != nil {
		panic(http.ErrAbortHandler)
	}
}

func (s *Server) handlePutObject(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	ctx := r.Context()
	key, ok := s.validateObjectRouteKey(w, r.PathValue("key"), rule)
	if !ok {
		return
	}
	maxEncoded := maxEncodedUploadBytes(s.cfg.MaxFileSize)
	limitedBody := http.MaxBytesReader(w, r.Body, maxEncoded)

	tmp, cleanup, err := createTempFile("bakguard-srv-obj-*")
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "allocate temp storage")
		return
	}
	defer cleanup()

	n, err := io.Copy(tmp, limitedBody)
	if err != nil {
		writeBodyReadError(w, err)
		return
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "rewind object")
		return
	}
	if err := s.store.Put(ctx, key, tmp, n); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "store object")
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"key": key, "size": n})
}

func (s *Server) handleDeleteObject(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	key, ok := s.validateObjectRouteKey(w, r.PathValue("key"), rule)
	if !ok {
		return
	}
	if err := s.store.Delete(r.Context(), key); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]string{"deleted": key})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request, rule *compiledTokenRule) {
	ctx := r.Context()
	resp := StatsResponse{
		Indexed: s.indexed,
		Mode:    s.mode,
	}

	if !s.indexed || s.catalog == nil {
		manObjs, err := s.store.List(ctx, "manifests/")
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "list manifests")
			return
		}
		for _, m := range manObjs {
			if host, _, ok := parseManifestObjectKey(m.Key); ok && rule.allowsHost(host) {
				resp.SnapshotCount++
			}
		}
		if rule.rule.HostPrefix == "" {
			blobObjs, err := s.store.List(ctx, "blobs/sha256/")
			if err != nil {
				writeJSONError(w, http.StatusInternalServerError, "list blobs")
				return
			}
			for _, b := range blobObjs {
				if isCanonicalCASBlobKey(b.Key) {
					resp.UniqueBlobCount++
					resp.BlobDiskSize += b.Size
				}
			}
		}
		writeJSONResponse(w, http.StatusOK, resp)
		return
	}

	if rule.rule.HostPrefix == "" {
		blobObjs, err := s.store.List(ctx, "blobs/sha256/")
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "list blobs")
			return
		}
		var blobDiskCount, blobDiskSize int64
		for _, b := range blobObjs {
			if isCanonicalCASBlobKey(b.Key) {
				blobDiskCount++
				blobDiskSize += b.Size
			}
		}
		catStats, err := s.catalog.Stats()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "compute catalog stats")
			return
		}
		resp.SnapshotCount = catStats.SnapshotCount
		resp.TotalLogicalSize = catStats.TotalLogicalSize
		resp.TotalFileCount = catStats.TotalFileCount
		resp.UniqueBlobCount = blobDiskCount
		resp.UniqueBlobSize = catStats.UniqueBlobSize
		resp.BlobDiskSize = blobDiskSize
		resp.ByClass = catStats.ByClass
		if resp.UniqueBlobCount == 0 && catStats.UniqueBlobCount > 0 {
			resp.UniqueBlobCount = catStats.UniqueBlobCount
		}
	} else {
		sums, err := s.catalog.Find(catalog.FindQuery{HostPrefix: rule.rule.HostPrefix})
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "query host-scoped snapshots")
			return
		}
		byClass := make(map[cas.RetentionClass]int64)
		for _, sum := range sums {
			if !rule.allowsHost(sum.HostID) {
				continue
			}
			resp.SnapshotCount++
			resp.TotalLogicalSize += sum.TotalSize
			resp.TotalFileCount += int64(sum.FileCount)
			byClass[sum.RetentionClass]++
		}
		resp.ByClass = byClass

		allowedBlobs, err := s.catalog.AllowedBlobsForHostPrefix(rule.rule.HostPrefix)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "compute host-scoped blob stats")
			return
		}
		var diskCount, diskSize, logicalBlobSize int64
		for sha, logicalSz := range allowedBlobs {
			logicalBlobSize += logicalSz
			blobKey, err := cas.BlobKey(sha)
			if err != nil {
				continue
			}
			info, err := s.store.Stat(ctx, blobKey)
			if err == nil {
				diskCount++
				diskSize += info.Size
			}
		}
		resp.UniqueBlobSize = logicalBlobSize
		resp.BlobDiskSize = diskSize
		if diskCount > 0 {
			resp.UniqueBlobCount = diskCount
		} else {
			resp.UniqueBlobCount = int64(len(allowedBlobs))
		}
	}

	if resp.BlobDiskSize > 0 && resp.TotalLogicalSize > 0 {
		resp.DedupRatio = float64(resp.TotalLogicalSize) / float64(resp.BlobDiskSize)
	}
	writeJSONResponse(w, http.StatusOK, resp)
}

func (s *Server) handleGC(w http.ResponseWriter, r *http.Request, _ *compiledTokenRule) {
	repo := s.currentRepo()
	if !s.indexed || repo == nil {
		writeJSONError(w, http.StatusConflict, ErrOpaqueMode.Error())
		return
	}

	dryRun := false
	if rawDry := strings.TrimSpace(r.URL.Query().Get("dry_run")); rawDry != "" {
		parsed, err := strconv.ParseBool(rawDry)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid dry_run boolean")
			return
		}
		dryRun = parsed
	}

	grace := s.cfg.GCGraceWindow
	if rawGrace := strings.TrimSpace(r.URL.Query().Get("grace")); rawGrace != "" {
		parsed, err := time.ParseDuration(rawGrace)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid grace duration")
			return
		}
		if parsed <= 0 {
			grace = -1
		} else {
			grace = parsed
		}
	}

	s.gcMu.Lock()
	defer s.gcMu.Unlock()
	s.reindexMu.RLock()
	defer s.reindexMu.RUnlock()

	eng := &snapshot.Engine{
		Repo:    repo,
		Catalog: s.catalog,
		HostID:  "server",
	}
	res, err := eng.GC(r.Context(), snapshot.GCOptions{
		GraceWindow: grace,
		DryRun:      dryRun,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("gc failed: %v", err))
		return
	}
	writeJSONResponse(w, http.StatusOK, res)
}

func (s *Server) handleReindex(w http.ResponseWriter, r *http.Request, _ *compiledTokenRule) {
	n, err := s.Reindex(r.Context())
	if err != nil {
		if errors.Is(err, ErrOpaqueMode) {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("reindex failed: %v", err))
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]int{"reindexed": n})
}

func (s *Server) checkSnapshotOwnership(snapshotID, targetHost string, rule *compiledTokenRule) (int, string) {
	existing, _, _, err := s.catalog.GetSnapshot(snapshotID)
	if err == nil {
		if !rule.allowsHost(existing.HostID) {
			return http.StatusForbidden, "snapshot_id belongs to a host outside token host_prefix"
		}
		if existing.HostID != targetHost {
			return http.StatusConflict, "snapshot_id already belongs to another host_id"
		}
		return 0, ""
	}
	if !errors.Is(err, catalog.ErrNotFound) {
		return http.StatusInternalServerError, "lookup snapshot ownership"
	}
	return 0, ""
}

func (s *Server) validateObjectRouteKey(w http.ResponseWriter, rawKey string, rule *compiledTokenRule) (string, bool) {
	if err := store.ValidateKey(rawKey); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid object key")
		return "", false
	}
	if s.isReservedObjectKey(rawKey) {
		writeJSONError(w, http.StatusForbidden, "object key is reserved")
		return "", false
	}
	if rule.rule.HostPrefix != "" {
		nsPrefix := strings.TrimSuffix(rule.rule.HostPrefix, "/") + "/"
		if !strings.HasPrefix(rawKey, nsPrefix) {
			writeJSONError(w, http.StatusForbidden, "token host_prefix forbids object key access")
			return "", false
		}
	}
	return rawKey, true
}

func (s *Server) isReservedObjectKey(key string) bool {
	if key == cas.RepoConfigKey || s.isInternalIndexKey(key) {
		return true
	}
	for _, prefix := range []string{"locks", "blobs", "manifests"} {
		if key == prefix || strings.HasPrefix(key, prefix+"/") {
			return true
		}
	}
	return false
}

func isCanonicalCASBlobKey(key string) bool {
	if !strings.HasPrefix(key, "blobs/sha256/") {
		return false
	}
	parts := strings.Split(key, "/")
	if len(parts) != 5 {
		return false
	}
	sha := parts[4]
	return cas.IsValidSHA256Hex(sha) && parts[2] == sha[0:2] && parts[3] == sha[2:4]
}

func parseManifestObjectKey(key string) (host, id string, ok bool) {
	if !strings.HasPrefix(key, "manifests/") || !strings.HasSuffix(key, ".json") {
		return "", "", false
	}
	parts := strings.Split(key, "/")
	if len(parts) != 3 {
		return "", "", false
	}
	host = parts[1]
	id = strings.TrimSuffix(parts[2], ".json")
	if _, err := cas.ManifestKey(host, id); err != nil {
		return "", "", false
	}
	return host, id, true
}

type manifestForbiddenErr struct{ msg string }

func (e manifestForbiddenErr) Error() string { return e.msg }

type manifestBadRequestErr struct{ msg string }

func (e manifestBadRequestErr) Error() string { return e.msg }

func decodeManifestObjectJSON(raw []byte) (cas.ManifestV1, error) {
	trimmed := bytes.TrimSpace(raw)
	if !bytes.HasPrefix(trimmed, []byte("{")) {
		return cas.ManifestV1{}, manifestBadRequestErr{"manifest must be a JSON object"}
	}
	var m cas.ManifestV1
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return cas.ManifestV1{}, manifestBadRequestErr{"invalid manifest json"}
	}
	return m, nil
}

func validateManifestMatch(m *cas.ManifestV1, host, id string, rule *compiledTokenRule) error {
	if m.SchemaVersion != cas.SchemaVersion {
		return manifestBadRequestErr{fmt.Sprintf("unsupported manifest schema_version %d (want %d)", m.SchemaVersion, cas.SchemaVersion)}
	}
	if _, err := cas.ManifestKey(m.HostID, m.SnapshotID); err != nil {
		return manifestBadRequestErr{err.Error()}
	}
	if host != "" && m.HostID != host {
		return manifestBadRequestErr{"manifest host_id does not match URL host"}
	}
	if id != "" && m.SnapshotID != id {
		return manifestBadRequestErr{"manifest snapshot_id does not match URL id"}
	}
	if !rule.allowsHost(m.HostID) {
		return manifestForbiddenErr{"token host_prefix forbids target host_id"}
	}
	return nil
}

func writeManifestValidationError(w http.ResponseWriter, err error) {
	var forb manifestForbiddenErr
	if errors.As(err, &forb) {
		writeJSONError(w, http.StatusForbidden, forb.Error())
		return
	}
	writeJSONError(w, http.StatusBadRequest, err.Error())
}

func parseFindQuery(r *http.Request) (catalog.FindQuery, error) {
	qVals := r.URL.Query()
	fq := catalog.FindQuery{
		Query:       strings.TrimSpace(qVals.Get("q")),
		PathPrefix:  strings.TrimSpace(qVals.Get("path")),
		PathGlob:    strings.TrimSpace(qVals.Get("glob")),
		Project:     strings.TrimSpace(qVals.Get("project")),
		HostID:      strings.TrimSpace(qVals.Get("host")),
		Actor:       strings.TrimSpace(qVals.Get("actor")),
		Tag:         strings.TrimSpace(qVals.Get("tag")),
		ContentHash: strings.TrimSpace(qVals.Get("hash")),
		Remote:      strings.TrimSpace(qVals.Get("remote")),
	}
	if cls := strings.TrimSpace(qVals.Get("class")); cls != "" {
		parsed, err := cas.ParseRetentionClass(cls)
		if err != nil {
			return catalog.FindQuery{}, err
		}
		fq.RetentionClass = parsed
	}
	if rawSens := strings.TrimSpace(qVals.Get("sensitive")); rawSens != "" {
		b, err := strconv.ParseBool(rawSens)
		if err != nil {
			return catalog.FindQuery{}, fmt.Errorf("invalid sensitive flag %q", rawSens)
		}
		fq.Sensitive = &b
	}
	if rawLocal := strings.TrimSpace(qVals.Get("has_local_blobs")); rawLocal != "" {
		b, err := strconv.ParseBool(rawLocal)
		if err != nil {
			return catalog.FindQuery{}, fmt.Errorf("invalid has_local_blobs flag %q", rawLocal)
		}
		fq.HasLocalBlobs = &b
	}
	if rawSince := strings.TrimSpace(qVals.Get("since")); rawSince != "" {
		t, err := time.Parse(time.RFC3339Nano, rawSince)
		if err != nil {
			return catalog.FindQuery{}, fmt.Errorf("invalid since timestamp %q", rawSince)
		}
		fq.Since = t.UTC()
	}
	if rawUntil := strings.TrimSpace(qVals.Get("until")); rawUntil != "" {
		t, err := time.Parse(time.RFC3339Nano, rawUntil)
		if err != nil {
			return catalog.FindQuery{}, fmt.Errorf("invalid until timestamp %q", rawUntil)
		}
		fq.Until = t.UTC()
	}
	if rawLimit := strings.TrimSpace(qVals.Get("limit")); rawLimit != "" {
		lim, err := strconv.Atoi(rawLimit)
		if err != nil || lim < 0 {
			return catalog.FindQuery{}, fmt.Errorf("invalid limit %q", rawLimit)
		}
		fq.Limit = lim
	}
	return fq, nil
}

func maxEncodedUploadBytes(maxPlain int64) int64 {
	if maxPlain <= 0 {
		maxPlain = DefaultMaxFileSize
	}
	overhead := max(int64(1<<20), maxPlain/8)
	if maxPlain > (1<<62)-overhead {
		return 1 << 62
	}
	return maxPlain + overhead
}

func readBoundedBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	lr := http.MaxBytesReader(w, r.Body, limit)
	return io.ReadAll(lr)
}

func writeBodyReadError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "request body exceeds maximum size")
		return
	}
	writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("read body: %v", err))
}

func writeBlobDecodeError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) || errors.Is(err, errDecompressedTooLarge) {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "blob payload exceeds max_file_size")
		return
	}
	writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid BKG1 blob stream: %v", err))
}

func writeStoreError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeJSONError(w, http.StatusNotFound, "not found")
		return
	}
	if errors.Is(err, store.ErrInvalidKey) {
		writeJSONError(w, http.StatusBadRequest, "invalid key")
		return
	}
	writeJSONError(w, http.StatusInternalServerError, "storage operation failed")
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSONResponse(w, status, map[string]string{"error": msg})
}

func writeJSONResponse(w http.ResponseWriter, status int, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		http.Error(w, `{"error":"internal encode error"}`, http.StatusInternalServerError)
		return
	}
	raw = append(raw, '\n')
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func createTempFile(pattern string) (*os.File, func(), error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return nil, nil, err
	}
	p := f.Name()
	return f, func() {
		_ = f.Close()
		_ = os.Remove(p)
	}, nil
}
