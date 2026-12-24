package gdrive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/local"
)

const (
	// DefaultBaseURL is the base URL for Google Drive REST API v3 metadata/media operations.
	DefaultBaseURL = "https://www.googleapis.com/drive/v3"
	// DefaultUploadURL is the base URL for Google Drive REST API v3 upload operations.
	DefaultUploadURL = "https://www.googleapis.com/upload/drive/v3"
	// DefaultRootFolderName is the default user-visible Drive folder used under drive.file.
	DefaultRootFolderName = "BakGuard"
	// DefaultResumableThreshold is the payload size threshold (5 MiB) above which uploads use resumable sessions.
	DefaultResumableThreshold int64 = 5 << 20

	apiStoreType              = "gdrive"
	folderMimeType            = "application/vnd.google-apps.folder"
	defaultResumableChunkSize = int64(2 << 20) // 2 MiB (multiple of Google Drive's 256 KiB chunk unit)
	defaultAPIHTTPTimeout     = 120 * time.Second
	fileFields                = "id,name,size,modifiedTime,md5Checksum,mimeType"
)

var (
	_ store.Store = (*APIStore)(nil)

	errParentFolderGone = errors.New("gdrive store: parent folder not found")
)

// APIConfig configures a native Google Drive REST API v3 store.Store.
type APIConfig struct {
	Name               string
	Prefix             string
	RootFolderName     string
	OAuth              OAuthConfig
	BaseURL            string
	UploadURL          string
	ResumableThreshold int64
	HTTPClient         *http.Client
	Now                func() time.Time
}

// APIStore implements store.Store directly against Google Drive REST API v3.
// It deliberately does NOT implement store.AtomicLocker.
type APIStore struct {
	name               string
	prefix             string
	oauth              OAuthConfig
	baseURL            string
	uploadURL          string
	space              string
	topParentID        string
	baseSegments       []string
	resumableThreshold int64
	client             *http.Client
	now                func() time.Time

	tokenMu sync.Mutex
	token   *Token

	folderFlightMu sync.Mutex
	folderFlight   map[string]*folderCall
	folderMu       sync.RWMutex
	folderCache    map[string]string
}

type folderCall struct {
	done chan struct{}
	id   string
	err  error
}

// NewAPIStore validates cfg and constructs an APIStore.
func NewAPIStore(name string, cfg APIConfig) (*APIStore, error) {
	storeName := strings.TrimSpace(name)
	if storeName == "" {
		storeName = strings.TrimSpace(cfg.Name)
	}
	if storeName == "" {
		return nil, errors.New("gdrive store: name is required")
	}

	prefix := strings.Trim(strings.TrimSpace(cfg.Prefix), "/")
	if prefix != "" {
		if err := store.ValidatePrefix(prefix); err != nil {
			return nil, fmt.Errorf("gdrive store: invalid prefix: %w", err)
		}
	}

	rawBase := strings.TrimSpace(cfg.BaseURL)
	if rawBase == "" {
		rawBase = DefaultBaseURL
	}
	baseU, err := validateHTTPURL(rawBase, "base_url")
	if err != nil {
		return nil, fmt.Errorf("gdrive store: %w", err)
	}
	baseU.RawQuery = ""
	baseU.Fragment = ""

	rawUpload := strings.TrimSpace(cfg.UploadURL)
	if rawUpload == "" {
		rawUpload = DefaultUploadURL
	}
	uploadU, err := validateHTTPURL(rawUpload, "upload_url")
	if err != nil {
		return nil, fmt.Errorf("gdrive store: %w", err)
	}
	uploadU.RawQuery = ""
	uploadU.Fragment = ""

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultAPIHTTPTimeout}
	}

	oauthCfg := cfg.OAuth
	if oauthCfg.HTTPClient == nil {
		oauthCfg.HTTPClient = client
	}
	oauthCfg = oauthCfg.resolved()

	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	threshold := cfg.ResumableThreshold
	if threshold <= 0 {
		threshold = DefaultResumableThreshold
	}

	space := "drive"
	topParentID := "root"
	var baseSegments []string
	if oauthCfg.Scope == ScopeDriveAppData {
		space = "appDataFolder"
		topParentID = "appDataFolder"
		baseSegments = splitNonEmptyPath(prefix)
	} else {
		rootName := strings.Trim(strings.TrimSpace(cfg.RootFolderName), "/")
		if rootName == "" {
			rootName = DefaultRootFolderName
		}
		if err := store.ValidateKey(rootName); err != nil {
			return nil, fmt.Errorf("gdrive store: invalid root_folder_name: %w", err)
		}
		baseSegments = append(splitNonEmptyPath(rootName), splitNonEmptyPath(prefix)...)
	}

	return &APIStore{
		name:               storeName,
		prefix:             prefix,
		oauth:              oauthCfg,
		baseURL:            strings.TrimSuffix(baseU.String(), "/"),
		uploadURL:          strings.TrimSuffix(uploadU.String(), "/"),
		space:              space,
		topParentID:        topParentID,
		baseSegments:       baseSegments,
		resumableThreshold: threshold,
		client:             client,
		now:                nowFn,
		folderFlight:       make(map[string]*folderCall),
		folderCache:        make(map[string]string),
	}, nil
}

// Name returns the configured store name.
func (s *APIStore) Name() string {
	return s.name
}

// Type returns "gdrive".
func (s *APIStore) Type() string {
	return apiStoreType
}

// Put writes r to key, using multipart upload for payloads <= ResumableThreshold
// (and known size >= 0) and resumable upload sessions otherwise.
func (s *APIStore) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("gdrive store: nil reader for key %q", key)
	}
	if err := store.ValidateKey(key); err != nil {
		return err
	}

	dir, name := splitObjectKey(key)

	if size >= 0 && size <= s.resumableThreshold {
		// Buffer bounded small payload (<= ResumableThreshold) once so both 401 and
		// stale-parent-cache retries remain safe without rewinding r.
		payload, err := readExactBytes(r, size)
		if err != nil {
			return fmt.Errorf("gdrive store: read payload for %q: %w", key, err)
		}
		return s.withParentRetry(ctx, dir, func(parentID string) error {
			existingID, err := s.lookupExistingFileID(ctx, parentID, name)
			if err != nil {
				return err
			}
			return s.uploadMultipart(ctx, parentID, name, existingID, payload)
		})
	}

	var sessionURI string
	err := s.withParentRetry(ctx, dir, func(parentID string) error {
		existingID, err := s.lookupExistingFileID(ctx, parentID, name)
		if err != nil {
			return err
		}
		uri, err := s.initiateResumableUpload(ctx, parentID, name, existingID, size)
		if err != nil {
			return err
		}
		sessionURI = uri
		return nil
	})
	if err != nil {
		return err
	}
	return s.uploadResumableChunks(ctx, key, sessionURI, r, size)
}

func (s *APIStore) withParentRetry(ctx context.Context, dir string, fn func(parentID string) error) error {
	for attempt := range 2 {
		parentID, err := s.resolveDir(ctx, dir, true)
		if err != nil {
			if attempt == 0 && errors.Is(err, errParentFolderGone) {
				s.invalidateAllFolders()
				continue
			}
			return err
		}
		err = fn(parentID)
		if attempt == 0 && errors.Is(err, errParentFolderGone) {
			s.invalidateAllFolders()
			continue
		}
		return err
	}
	return nil
}

func (s *APIStore) lookupExistingFileID(ctx context.Context, parentID, name string) (string, error) {
	f, err := s.findFile(ctx, parentID, name)
	if err == nil {
		return f.ID, nil
	}
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	return "", err
}

// Get opens key for reading, returning store.ErrNotFound if it does not exist.
func (s *APIStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidateKey(key); err != nil {
		return nil, err
	}

	f, err := s.resolveFile(ctx, key)
	if err != nil {
		return nil, err
	}

	target := s.baseURL + "/files/" + url.PathEscape(f.ID) + "?alt=media"
	resp, tok, err := s.doAuthRequest(ctx, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		return req, nil
	})
	if err != nil {
		return nil, fmt.Errorf("gdrive store: get %q: %w", key, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		drainAndClose(resp.Body)
		return nil, fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := s.statusError("get", key, resp, tok)
		drainAndClose(resp.Body)
		return nil, err
	}
	return resp.Body, nil
}

// Stat retrieves metadata for key, returning store.ErrNotFound if it does not exist.
func (s *APIStore) Stat(ctx context.Context, key string) (store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return store.ObjectInfo{}, err
	}
	if err := store.ValidateKey(key); err != nil {
		return store.ObjectInfo{}, err
	}

	f, err := s.resolveFile(ctx, key)
	if err != nil {
		return store.ObjectInfo{}, err
	}
	return s.toObjectInfo(key, f), nil
}

// List recursively walks the Drive folder tree under root/prefix, returning
// sorted ObjectInfo entries with normalized "/" keys.
func (s *APIStore) List(ctx context.Context, prefix string) ([]store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidatePrefix(prefix); err != nil {
		return nil, err
	}

	startRel := startDirForPrefix(prefix)
	startFolderID, err := s.resolveDir(ctx, startRel, false)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("gdrive store: list %q: %w", prefix, err)
	}

	type queueItem struct {
		rel      string
		folderID string
	}
	queue := []queueItem{{rel: startRel, folderID: startFolderID}}
	visited := make(map[string]bool)
	var out []store.ObjectInfo

	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cur := queue[0]
		queue = queue[1:]
		if visited[cur.folderID] {
			continue
		}
		visited[cur.folderID] = true

		children, err := s.listFolderChildren(ctx, cur.folderID)
		if err != nil {
			return nil, fmt.Errorf("gdrive store: list %q: %w", prefix, err)
		}

		for _, child := range children {
			if child.Name == "" || child.Name == "." || child.Name == ".." || strings.ContainsAny(child.Name, "/\\\x00") {
				continue
			}
			relKey := child.Name
			if cur.rel != "" {
				relKey = cur.rel + "/" + child.Name
			}
			if child.MimeType == folderMimeType {
				s.cacheFolder(relKey, child.ID)
				if local.DirMayMatchPrefix(relKey, prefix) && !visited[child.ID] {
					queue = append(queue, queueItem{rel: relKey, folderID: child.ID})
				}
				continue
			}
			if prefix != "" && !strings.HasPrefix(relKey, prefix) {
				continue
			}
			out = append(out, s.toObjectInfo(relKey, child))
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].Key < out[j].Key
	})
	return out, nil
}

// Delete removes key from Drive, returning store.ErrNotFound if it does not exist.
func (s *APIStore) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := store.ValidateKey(key); err != nil {
		return err
	}

	f, err := s.resolveFile(ctx, key)
	if err != nil {
		return err
	}

	target := s.baseURL + "/files/" + url.PathEscape(f.ID)
	resp, tok, err := s.doAuthRequest(ctx, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		return req, nil
	})
	if err != nil {
		return fmt.Errorf("gdrive store: delete %q: %w", key, err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusNotFound {
		dir, _ := splitObjectKey(key)
		s.invalidateFolderPrefix(dir)
		return fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return s.statusError("delete", key, resp, tok)
	}
	return nil
}

// Ping verifies OAuth token availability/refresh and Google Drive API reachability.
func (s *APIStore) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	q := url.Values{}
	q.Set("pageSize", "1")
	q.Set("spaces", s.space)
	q.Set("fields", "files(id)")
	target := s.baseURL + "/files?" + q.Encode()

	resp, tok, err := s.doAuthRequest(ctx, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		return req, nil
	})
	if err != nil {
		return fmt.Errorf("gdrive store: ping: %w", err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return s.statusError("ping", "", resp, tok)
	}
	return nil
}

func (s *APIStore) getAccessToken(ctx context.Context) (string, error) {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()

	if s.token == nil {
		if s.oauth.TokenFile == "" {
			return "", errors.New("gdrive store: no OAuth token loaded and token_file is empty")
		}
		tok, err := LoadToken(s.oauth.TokenFile)
		if err != nil {
			return "", fmt.Errorf("gdrive store: %w", err)
		}
		s.token = tok
	}

	if s.token.Valid(s.now()) {
		return s.token.AccessToken, nil
	}

	if strings.TrimSpace(s.token.RefreshToken) == "" {
		return "", errors.New("gdrive store: access token expired and no refresh_token is available")
	}

	refreshed, err := refreshTokenAt(ctx, s.oauth, s.token.RefreshToken, s.now)
	if err != nil {
		return "", fmt.Errorf("gdrive store: refresh token: %w", err)
	}
	s.token = refreshed
	return s.token.AccessToken, nil
}

func (s *APIStore) refreshOnUnauthorized(ctx context.Context, failedToken string) (string, error) {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()

	if s.token == nil && s.oauth.TokenFile != "" {
		tok, err := LoadToken(s.oauth.TokenFile)
		if err != nil {
			return "", fmt.Errorf("gdrive store: %w", err)
		}
		s.token = tok
	}
	if s.token == nil {
		return "", errors.New("gdrive store: unauthorized and no OAuth token available")
	}
	// Another goroutine may already have refreshed the token while we waited for tokenMu.
	if s.token.AccessToken != failedToken && s.token.Valid(s.now()) {
		return s.token.AccessToken, nil
	}
	if strings.TrimSpace(s.token.RefreshToken) == "" {
		return "", errors.New("gdrive store: unauthorized and no refresh_token is available")
	}

	refreshed, err := refreshTokenAt(ctx, s.oauth, s.token.RefreshToken, s.now)
	if err != nil {
		return "", fmt.Errorf("gdrive store: refresh token after 401: %w", err)
	}
	s.token = refreshed
	return s.token.AccessToken, nil
}

func (s *APIStore) doAuthRequest(ctx context.Context, buildReq func(token string) (*http.Request, error)) (*http.Response, string, error) {
	token, err := s.getAccessToken(ctx)
	if err != nil {
		return nil, "", err
	}

	const maxAttempts = 5
	refreshedAuth := false
	backoff := 450 * time.Millisecond
	transportBackoff := 500 * time.Millisecond

	for attempt := range maxAttempts {
		req, err := buildReq(token)
		if err != nil {
			return nil, token, s.redactErr(err, token)
		}
		resp, err := s.client.Do(req)
		if err != nil {
			if ctx.Err() == nil && isRetryableTransportError(err) && attempt < maxAttempts-1 {
				select {
				case <-ctx.Done():
					return nil, token, ctx.Err()
				case <-time.After(transportBackoff):
				}
				transportBackoff *= 2
				if transportBackoff > 8*time.Second {
					transportBackoff = 8 * time.Second
				}
				continue
			}
			return nil, token, s.redactErr(err, token)
		}
		if resp.StatusCode == http.StatusUnauthorized && !refreshedAuth {
			drainAndClose(resp.Body)
			nextTok, refreshErr := s.refreshOnUnauthorized(ctx, token)
			if refreshErr != nil {
				return nil, token, refreshErr
			}
			token = nextTok
			refreshedAuth = true
			continue
		}
		if isRetryableDriveStatus(resp.StatusCode) && attempt < maxAttempts-1 {
			wait := retryAfterDuration(resp.Header.Get("Retry-After"), backoff)
			drainAndClose(resp.Body)
			select {
			case <-ctx.Done():
				return nil, token, ctx.Err()
			case <-time.After(wait):
			}
			backoff *= 2
			continue
		}
		return resp, token, nil
	}
	return nil, token, errors.New("gdrive store: unexpected auth retry exhaustion")
}

func isRetryableDriveStatus(code int) bool {
	return code == http.StatusTooManyRequests ||
		code == http.StatusInternalServerError ||
		code == http.StatusBadGateway ||
		code == http.StatusServiceUnavailable ||
		code == http.StatusGatewayTimeout
}

func isRetryableTransportError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{
		"client.timeout",
		"connection reset",
		"broken pipe",
		"tls handshake timeout",
		"unexpected eof",
		"http2: client connection lost",
		"server closed idle connection",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func retryAfterDuration(header string, fallback time.Duration) time.Duration {
	if secs, err := strconv.Atoi(strings.TrimSpace(header)); err == nil && secs > 0 {
		d := time.Duration(secs) * time.Second
		if d > 15*time.Second {
			return 15 * time.Second
		}
		return d
	}
	if fallback > 10*time.Second {
		return 10 * time.Second
	}
	return fallback
}

func (s *APIStore) resolveFile(ctx context.Context, key string) (driveFile, error) {
	dir, name := splitObjectKey(key)
	parentID, err := s.resolveDir(ctx, dir, false)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return driveFile{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
		}
		return driveFile{}, err
	}
	f, err := s.findFile(ctx, parentID, name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return driveFile{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
		}
		return driveFile{}, err
	}
	return f, nil
}

func (s *APIStore) resolveDir(ctx context.Context, relDir string, create bool) (string, error) {
	relDir = strings.Trim(relDir, "/")
	if id, ok := s.getCachedFolder(relDir); ok {
		return id, nil
	}

	baseID, err := s.resolveBaseFolder(ctx, create)
	if err != nil {
		return "", err
	}
	if relDir == "" {
		return baseID, nil
	}

	parentID := baseID
	var curPath string
	for _, seg := range strings.Split(relDir, "/") {
		if curPath == "" {
			curPath = seg
		} else {
			curPath = curPath + "/" + seg
		}
		if cached, ok := s.getCachedFolder(curPath); ok {
			parentID = cached
			continue
		}
		id, err := s.ensureFolderSegment(ctx, parentID, seg, create)
		if err != nil {
			return "", err
		}
		s.cacheFolder(curPath, id)
		parentID = id
	}
	return parentID, nil
}

func (s *APIStore) resolveBaseFolder(ctx context.Context, create bool) (string, error) {
	if id, ok := s.getCachedFolder(""); ok {
		return id, nil
	}
	if len(s.baseSegments) == 0 {
		s.cacheFolder("", s.topParentID)
		return s.topParentID, nil
	}

	parentID := s.topParentID
	var curKey string
	for _, seg := range s.baseSegments {
		if curKey == "" {
			curKey = "\x00base/" + seg
		} else {
			curKey = curKey + "/" + seg
		}
		if cached, ok := s.getCachedFolder(curKey); ok {
			parentID = cached
			continue
		}
		id, err := s.ensureFolderSegment(ctx, parentID, seg, create)
		if err != nil {
			return "", err
		}
		s.cacheFolder(curKey, id)
		parentID = id
	}
	s.cacheFolder("", parentID)
	return parentID, nil
}

func (s *APIStore) ensureFolderSegment(ctx context.Context, parentID, name string, create bool) (string, error) {
	if !create {
		return s.findFolder(ctx, parentID, name)
	}
	// Per-(parentID, name) singleflight so distinct blob subdirectories resolve/create
	// in parallel while concurrent callers never create duplicate parent folders.
	flightKey := parentID + "\x00" + name
	s.folderFlightMu.Lock()
	if call, ok := s.folderFlight[flightKey]; ok {
		s.folderFlightMu.Unlock()
		select {
		case <-call.done:
			return call.id, call.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	call := &folderCall{done: make(chan struct{})}
	s.folderFlight[flightKey] = call
	s.folderFlightMu.Unlock()

	id, err := s.findFolder(ctx, parentID, name)
	if errors.Is(err, store.ErrNotFound) {
		id, err = s.createFolder(ctx, parentID, name)
	}

	s.folderFlightMu.Lock()
	call.id = id
	call.err = err
	delete(s.folderFlight, flightKey)
	close(call.done)
	s.folderFlightMu.Unlock()
	return id, err
}

func (s *APIStore) findFolder(ctx context.Context, parentID, name string) (string, error) {
	q := fmt.Sprintf(
		"name = '%s' and '%s' in parents and mimeType = '%s' and trashed = false",
		escapeDriveQuery(name),
		escapeDriveQuery(parentID),
		folderMimeType,
	)
	files, _, err := s.queryFiles(ctx, q, "", 10)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", store.ErrNotFound
	}
	return files[0].ID, nil
}

func (s *APIStore) createFolder(ctx context.Context, parentID, name string) (string, error) {
	meta := struct {
		Name     string   `json:"name"`
		Parents  []string `json:"parents"`
		MimeType string   `json:"mimeType"`
	}{
		Name:     name,
		Parents:  []string{parentID},
		MimeType: folderMimeType,
	}
	rawMeta, err := json.Marshal(meta)
	if err != nil {
		return "", fmt.Errorf("gdrive store: marshal folder metadata: %w", err)
	}

	target := s.baseURL + "/files?fields=" + url.QueryEscape(fileFields)
	resp, tok, err := s.doAuthRequest(ctx, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(rawMeta))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json; charset=UTF-8")
		return req, nil
	})
	if err != nil {
		return "", fmt.Errorf("gdrive store: create folder %q: %w", name, err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusNotFound {
		return "", fmt.Errorf("%w: %s", errParentFolderGone, name)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", s.statusError("create folder", name, resp, tok)
	}
	var created driveFile
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&created); err != nil {
		return "", fmt.Errorf("gdrive store: decode created folder %q: %w", name, err)
	}
	if created.ID == "" {
		return "", fmt.Errorf("gdrive store: create folder %q returned empty id", name)
	}
	return created.ID, nil
}

func (s *APIStore) findFile(ctx context.Context, parentID, name string) (driveFile, error) {
	q := fmt.Sprintf(
		"name = '%s' and '%s' in parents and mimeType != '%s' and trashed = false",
		escapeDriveQuery(name),
		escapeDriveQuery(parentID),
		folderMimeType,
	)
	files, _, err := s.queryFiles(ctx, q, "", 10)
	if err != nil {
		return driveFile{}, err
	}
	if len(files) == 0 {
		return driveFile{}, store.ErrNotFound
	}
	return files[0], nil
}

func (s *APIStore) listFolderChildren(ctx context.Context, folderID string) ([]driveFile, error) {
	q := fmt.Sprintf("'%s' in parents and trashed = false", escapeDriveQuery(folderID))
	var all []driveFile
	pageToken := ""
	for {
		files, nextToken, err := s.queryFiles(ctx, q, pageToken, 1000)
		if err != nil {
			return nil, err
		}
		all = append(all, files...)
		if nextToken == "" {
			break
		}
		pageToken = nextToken
	}
	return all, nil
}

func (s *APIStore) queryFiles(ctx context.Context, queryExpr, pageToken string, pageSize int) ([]driveFile, string, error) {
	q := url.Values{}
	q.Set("q", queryExpr)
	q.Set("spaces", s.space)
	q.Set("fields", "nextPageToken,files("+fileFields+")")
	q.Set("pageSize", strconv.Itoa(pageSize))
	if pageToken != "" {
		q.Set("pageToken", pageToken)
	}
	target := s.baseURL + "/files?" + q.Encode()

	resp, tok, err := s.doAuthRequest(ctx, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		return req, nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("gdrive store: query files: %w", err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", s.statusError("query files", "", resp, tok)
	}

	var listResp struct {
		NextPageToken string      `json:"nextPageToken"`
		Files         []driveFile `json:"files"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&listResp); err != nil {
		return nil, "", fmt.Errorf("gdrive store: decode files response: %w", err)
	}
	return listResp.Files, listResp.NextPageToken, nil
}

func (s *APIStore) uploadMultipart(ctx context.Context, parentID, name, existingID string, payload []byte) error {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	metaHeader := make(textproto.MIMEHeader)
	metaHeader.Set("Content-Type", "application/json; charset=UTF-8")
	metaPart, err := mw.CreatePart(metaHeader)
	if err != nil {
		return fmt.Errorf("gdrive store: create multipart metadata part: %w", err)
	}
	metaBytes, err := marshalUploadMetadata(parentID, name, existingID != "")
	if err != nil {
		return err
	}
	if _, err := metaPart.Write(metaBytes); err != nil {
		return fmt.Errorf("gdrive store: write multipart metadata: %w", err)
	}

	dataHeader := make(textproto.MIMEHeader)
	dataHeader.Set("Content-Type", "application/octet-stream")
	dataPart, err := mw.CreatePart(dataHeader)
	if err != nil {
		return fmt.Errorf("gdrive store: create multipart data part: %w", err)
	}
	if len(payload) > 0 {
		if _, err := dataPart.Write(payload); err != nil {
			return fmt.Errorf("gdrive store: write multipart payload: %w", err)
		}
	}
	if err := mw.Close(); err != nil {
		return fmt.Errorf("gdrive store: close multipart body: %w", err)
	}

	method := http.MethodPost
	target := s.uploadURL + "/files"
	if existingID != "" {
		method = http.MethodPatch
		target += "/" + url.PathEscape(existingID)
	}
	target += "?uploadType=multipart&fields=" + url.QueryEscape(fileFields)

	rawBody := body.Bytes()
	contentType := "multipart/related; boundary=" + mw.Boundary()

	resp, tok, err := s.doAuthRequest(ctx, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(rawBody))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", contentType)
		req.ContentLength = int64(len(rawBody))
		return req, nil
	})
	if err != nil {
		return fmt.Errorf("gdrive store: multipart upload %q: %w", name, err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusNotFound && existingID == "" {
		return fmt.Errorf("%w: %s", errParentFolderGone, name)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return s.statusError("multipart upload", name, resp, tok)
	}
	return nil
}

func (s *APIStore) initiateResumableUpload(ctx context.Context, parentID, name, existingID string, size int64) (string, error) {
	metaBytes, err := marshalUploadMetadata(parentID, name, existingID != "")
	if err != nil {
		return "", err
	}

	method := http.MethodPost
	target := s.uploadURL + "/files"
	if existingID != "" {
		method = http.MethodPatch
		target += "/" + url.PathEscape(existingID)
	}
	target += "?uploadType=resumable&fields=" + url.QueryEscape(fileFields)

	resp, tok, err := s.doAuthRequest(ctx, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(metaBytes))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json; charset=UTF-8")
		req.Header.Set("X-Upload-Content-Type", "application/octet-stream")
		if size >= 0 {
			req.Header.Set("X-Upload-Content-Length", strconv.FormatInt(size, 10))
		}
		return req, nil
	})
	if err != nil {
		return "", fmt.Errorf("gdrive store: initiate resumable upload %q: %w", name, err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusNotFound && existingID == "" {
		return "", fmt.Errorf("%w: %s", errParentFolderGone, name)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", s.statusError("initiate resumable upload", name, resp, tok)
	}

	loc := strings.TrimSpace(resp.Header.Get("Location"))
	if loc == "" {
		return "", fmt.Errorf("gdrive store: resumable upload %q missing Location header", name)
	}
	baseParsed, parseErr := url.Parse(target)
	if parseErr == nil {
		if locParsed, err := baseParsed.Parse(loc); err == nil {
			loc = locParsed.String()
		}
	}
	return loc, nil
}

func (s *APIStore) uploadResumableChunks(ctx context.Context, key, sessionURI string, r io.Reader, size int64) error {
	if size >= 0 {
		return s.uploadKnownSizeChunks(ctx, key, sessionURI, r, size)
	}
	return s.uploadUnknownSizeChunks(ctx, key, sessionURI, r)
}

func (s *APIStore) uploadKnownSizeChunks(ctx context.Context, key, sessionURI string, r io.Reader, size int64) error {
	if size == 0 {
		completed, _, err := s.sendResumableChunk(ctx, key, sessionURI, nil, "bytes */0")
		if err != nil {
			return err
		}
		if !completed {
			return fmt.Errorf("gdrive store: resumable upload %q did not complete for empty payload", key)
		}
		return nil
	}

	buf := make([]byte, defaultResumableChunkSize)
	var offset int64
	for offset < size {
		toRead := min(defaultResumableChunkSize, size-offset)
		if _, err := io.ReadFull(r, buf[:toRead]); err != nil {
			return fmt.Errorf("gdrive store: read chunk for %q: %w", key, err)
		}
		completed, nextOffset, err := s.sendChunkWithPartialAck(ctx, key, sessionURI, buf[:toRead], offset, size, true)
		if err != nil {
			return err
		}
		offset = nextOffset
		if completed {
			return nil
		}
	}
	return fmt.Errorf("gdrive store: resumable upload %q remained incomplete after %d bytes", key, size)
}

func (s *APIStore) uploadUnknownSizeChunks(ctx context.Context, key, sessionURI string, r io.Reader) error {
	buf := make([]byte, defaultResumableChunkSize+1)
	var (
		offset    int64
		haveCarry bool
		carryByte byte
	)

	for {
		startIdx := 0
		if haveCarry {
			buf[0] = carryByte
			startIdx = 1
		}
		nRead, err := readUpTo(r, buf[startIdx:])
		if err != nil {
			return fmt.Errorf("gdrive store: read stream for %q: %w", key, err)
		}
		totalInBuf := startIdx + nRead
		if totalInBuf == 0 {
			completed, _, err := s.sendResumableChunk(ctx, key, sessionURI, nil, "bytes */0")
			if err != nil {
				return err
			}
			if !completed {
				return fmt.Errorf("gdrive store: resumable upload %q did not complete for empty stream", key)
			}
			return nil
		}

		isFinal := int64(totalInBuf) <= defaultResumableChunkSize
		chunkLen := totalInBuf
		if !isFinal {
			chunkLen = int(defaultResumableChunkSize)
			carryByte = buf[defaultResumableChunkSize]
			haveCarry = true
		} else {
			haveCarry = false
		}

		total := int64(-1)
		if isFinal {
			total = offset + int64(chunkLen)
		}
		completed, nextOffset, err := s.sendChunkWithPartialAck(ctx, key, sessionURI, buf[:chunkLen], offset, total, isFinal)
		if err != nil {
			return err
		}
		offset = nextOffset
		if completed {
			if !isFinal {
				return fmt.Errorf("gdrive store: resumable upload %q completed prematurely", key)
			}
			return nil
		}
		if isFinal {
			return fmt.Errorf("gdrive store: resumable upload %q did not complete on final chunk", key)
		}
	}
}

func (s *APIStore) sendChunkWithPartialAck(ctx context.Context, key, sessionURI string, chunk []byte, startOffset, total int64, allowFinal bool) (bool, int64, error) {
	pos := 0
	for pos < len(chunk) {
		curOffset := startOffset + int64(pos)
		sub := chunk[pos:]
		endByte := curOffset + int64(len(sub)) - 1
		totalStr := "*"
		if total >= 0 && allowFinal {
			totalStr = strconv.FormatInt(total, 10)
		}
		contentRange := fmt.Sprintf("bytes %d-%d/%s", curOffset, endByte, totalStr)

		completed, ackEnd, err := s.sendResumableChunk(ctx, key, sessionURI, sub, contentRange)
		if err != nil {
			return false, curOffset, err
		}
		if completed {
			return true, startOffset + int64(len(chunk)), nil
		}
		if ackEnd >= 0 {
			nextOffset := ackEnd + 1
			if nextOffset <= curOffset || nextOffset > startOffset+int64(len(chunk)) {
				return false, curOffset, fmt.Errorf("gdrive store: invalid server Range ack %d for chunk [%d-%d]", ackEnd, curOffset, endByte)
			}
			pos = int(nextOffset - startOffset)
		} else {
			pos = len(chunk)
		}
	}
	return false, startOffset + int64(len(chunk)), nil
}

func (s *APIStore) sendResumableChunk(ctx context.Context, key, sessionURI string, chunk []byte, contentRange string) (completed bool, ackEnd int64, err error) {
	resp, tok, err := s.doAuthRequest(ctx, func(token string) (*http.Request, error) {
		var body io.Reader = http.NoBody
		if len(chunk) > 0 {
			body = bytes.NewReader(chunk)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, sessionURI, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Range", contentRange)
		req.ContentLength = int64(len(chunk))
		return req, nil
	})
	if err != nil {
		return false, -1, fmt.Errorf("gdrive store: resumable upload chunk %q: %w", key, err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusPermanentRedirect { // 308 Resume Incomplete
		end, ok := parseRangeAckEnd(resp.Header.Get("Range"))
		if ok {
			return false, end, nil
		}
		return false, -1, nil
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return true, -1, nil
	}
	return false, -1, s.statusError("resumable upload", key, resp, tok)
}

func (s *APIStore) toObjectInfo(key string, f driveFile) store.ObjectInfo {
	modTime := s.now().UTC()
	if strings.TrimSpace(f.ModifiedTime) != "" {
		if parsed, err := parseDriveTime(f.ModifiedTime); err == nil {
			modTime = parsed
		}
	}
	return store.ObjectInfo{
		Key:     key,
		Size:    int64(f.Size),
		ModTime: modTime,
		ETag:    f.MD5Checksum,
	}
}

func (s *APIStore) getCachedFolder(rel string) (string, bool) {
	s.folderMu.RLock()
	defer s.folderMu.RUnlock()
	id, ok := s.folderCache[rel]
	return id, ok
}

func (s *APIStore) cacheFolder(rel, id string) {
	if id == "" {
		return
	}
	s.folderMu.Lock()
	defer s.folderMu.Unlock()
	s.folderCache[rel] = id
}

func (s *APIStore) invalidateFolderPrefix(dir string) {
	dir = strings.Trim(dir, "/")
	s.folderMu.Lock()
	defer s.folderMu.Unlock()
	if dir == "" {
		return
	}
	delete(s.folderCache, dir)
	prefix := dir + "/"
	for k := range s.folderCache {
		if strings.HasPrefix(k, prefix) {
			delete(s.folderCache, k)
		}
	}
}

func (s *APIStore) invalidateAllFolders() {
	s.folderMu.Lock()
	defer s.folderMu.Unlock()
	clear(s.folderCache)
}

func (s *APIStore) statusError(op, key string, resp *http.Response, activeToken string) error {
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	msg := strings.TrimSpace(string(bytes.TrimSpace(snippet)))
	msg = s.redactString(msg, activeToken)
	if key != "" {
		if msg != "" {
			return fmt.Errorf("gdrive store: %s %q: HTTP %d: %s", op, key, resp.StatusCode, msg)
		}
		return fmt.Errorf("gdrive store: %s %q: HTTP %d", op, key, resp.StatusCode)
	}
	if msg != "" {
		return fmt.Errorf("gdrive store: %s: HTTP %d: %s", op, resp.StatusCode, msg)
	}
	return fmt.Errorf("gdrive store: %s: HTTP %d", op, resp.StatusCode)
}

func (s *APIStore) redactErr(err error, activeToken string) error {
	if err == nil {
		return nil
	}
	orig := err.Error()
	redacted := s.redactString(orig, activeToken)
	if redacted == orig {
		return err
	}
	return errors.New(redacted)
}

func (s *APIStore) redactString(text, activeToken string) string {
	if text == "" {
		return text
	}
	var secrets []string
	if activeToken != "" {
		secrets = append(secrets, activeToken)
	}
	if s.oauth.ClientSecret != "" {
		secrets = append(secrets, s.oauth.ClientSecret)
	}
	s.tokenMu.Lock()
	if s.token != nil {
		if s.token.AccessToken != "" {
			secrets = append(secrets, s.token.AccessToken)
		}
		if s.token.RefreshToken != "" {
			secrets = append(secrets, s.token.RefreshToken)
		}
	}
	s.tokenMu.Unlock()
	return redactText(text, secrets...)
}

type driveFile struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Size         jsonInt64 `json:"size"`
	ModifiedTime string    `json:"modifiedTime"`
	MD5Checksum  string    `json:"md5Checksum"`
	MimeType     string    `json:"mimeType"`
}

type jsonInt64 int64

func (n *jsonInt64) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*n = 0
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*n = 0
			return nil
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return err
		}
		*n = jsonInt64(v)
		return nil
	}
	var v int64
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return err
	}
	*n = jsonInt64(v)
	return nil
}

func marshalUploadMetadata(parentID, name string, isUpdate bool) ([]byte, error) {
	if isUpdate {
		return json.Marshal(struct {
			Name string `json:"name,omitempty"`
		}{Name: name})
	}
	return json.Marshal(struct {
		Name    string   `json:"name"`
		Parents []string `json:"parents"`
	}{
		Name:    name,
		Parents: []string{parentID},
	})
}

func escapeDriveQuery(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `'`, `\'`)
	return s
}

func splitObjectKey(key string) (dir, name string) {
	dir = path.Dir(key)
	if dir == "." {
		dir = ""
	}
	return dir, path.Base(key)
}

func splitNonEmptyPath(p string) []string {
	trimmed := strings.Trim(strings.TrimSpace(p), "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

func startDirForPrefix(prefix string) string {
	if prefix == "" {
		return ""
	}
	if strings.HasSuffix(prefix, "/") {
		return strings.TrimSuffix(prefix, "/")
	}
	dir := path.Dir(prefix)
	if dir == "." {
		return ""
	}
	return dir
}

func parseDriveTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp %q", raw)
}

func parseRangeAckEnd(header string) (int64, bool) {
	trimmed := strings.TrimSpace(header)
	if !strings.HasPrefix(trimmed, "bytes=") {
		return -1, false
	}
	rangePart := strings.TrimPrefix(trimmed, "bytes=")
	startStr, endStr, ok := strings.Cut(rangePart, "-")
	if !ok {
		return -1, false
	}
	if start, err := strconv.ParseInt(startStr, 10, 64); err != nil || start != 0 {
		return -1, false
	}
	end, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil || end < 0 {
		return -1, false
	}
	return end, true
}

func readExactBytes(r io.Reader, size int64) ([]byte, error) {
	if size == 0 {
		return nil, nil
	}
	buf := make([]byte, size)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func readUpTo(r io.Reader, dst []byte) (int, error) {
	total := 0
	for total < len(dst) {
		n, err := r.Read(dst[total:])
		total += n
		if err == io.EOF {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
	return total, nil
}
