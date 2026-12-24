package onedrive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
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
	// DefaultBaseURL is the Microsoft Graph REST API v1.0 base endpoint.
	DefaultBaseURL = "https://graph.microsoft.com/v1.0"
	// DefaultSimpleUploadThreshold is the 4 MiB threshold above which uploads use upload sessions.
	DefaultSimpleUploadThreshold int64 = 4 << 20
	// UploadChunkUnit is Microsoft Graph's required 320 KiB alignment unit for upload sessions.
	UploadChunkUnit int64 = 320 * 1024
	// DefaultChunkSize is 3.2 MiB (10 * 320 KiB) per chunked upload PUT.
	DefaultChunkSize int64 = UploadChunkUnit * 10

	apiStoreType          = "onedrive"
	defaultAPIHTTPTimeout = 120 * time.Second
	itemSelectFields      = "id,name,size,lastModifiedDateTime,eTag,file,folder"
)

var _ store.Store = (*APIStore)(nil)

// APIConfig configures a native Microsoft Graph OneDrive store.Store.
type APIConfig struct {
	Name                  string
	Prefix                string
	AccountType           string
	OAuth                 OAuthConfig
	BaseURL               string
	SimpleUploadThreshold int64
	ChunkSize             int64
	HTTPClient            *http.Client
	Now                   func() time.Time
}

// APIStore implements store.Store directly against Microsoft Graph OneDrive APIs.
// It deliberately does NOT implement store.AtomicLocker.
type APIStore struct {
	name                  string
	prefix                string
	accountType           string
	oauth                 OAuthConfig
	baseURL               string
	baseSegments          []string
	simpleUploadThreshold int64
	chunkSize             int64
	client                *http.Client
	now                   func() time.Time

	tokenMu sync.Mutex
	token   *Token
}

// NewAPIStore validates cfg and constructs a native Microsoft Graph OneDrive APIStore.
func NewAPIStore(name string, cfg APIConfig) (*APIStore, error) {
	storeName := strings.TrimSpace(name)
	if storeName == "" {
		storeName = strings.TrimSpace(cfg.Name)
	}
	if storeName == "" {
		return nil, errors.New("onedrive store: name is required")
	}

	prefix := strings.Trim(strings.TrimSpace(cfg.Prefix), "/")
	if prefix != "" {
		if err := store.ValidatePrefix(prefix); err != nil {
			return nil, fmt.Errorf("onedrive store: invalid prefix: %w", err)
		}
	}

	rawAcct := strings.TrimSpace(cfg.AccountType)
	rawOAuthAcct := strings.TrimSpace(cfg.OAuth.AccountType)
	if rawAcct != "" && rawOAuthAcct != "" && !strings.EqualFold(rawAcct, rawOAuthAcct) {
		return nil, fmt.Errorf("onedrive store: conflicting account_type %q and oauth account_type %q", rawAcct, rawOAuthAcct)
	}
	if rawAcct == "" {
		rawAcct = rawOAuthAcct
	}
	acct, err := normalizeAccountType(rawAcct)
	if err != nil {
		return nil, fmt.Errorf("onedrive store: %w", err)
	}

	rawBase := strings.TrimSpace(cfg.BaseURL)
	if rawBase == "" {
		rawBase = DefaultBaseURL
	}
	baseU, err := validateHTTPURL(rawBase, "base_url")
	if err != nil {
		return nil, fmt.Errorf("onedrive store: %w", err)
	}
	baseU.RawQuery = ""
	baseU.Fragment = ""

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultAPIHTTPTimeout}
	}

	oauthCfg := cfg.OAuth
	oauthCfg.AccountType = acct
	if oauthCfg.HTTPClient == nil {
		oauthCfg.HTTPClient = client
	}
	oauthCfg, err = oauthCfg.resolved()
	if err != nil {
		return nil, fmt.Errorf("onedrive store: %w", err)
	}

	threshold := cfg.SimpleUploadThreshold
	if threshold <= 0 {
		threshold = DefaultSimpleUploadThreshold
	}

	chunkSize := cfg.ChunkSize
	if chunkSize <= 0 {
		chunkSize = DefaultChunkSize
	} else if chunkSize%UploadChunkUnit != 0 {
		return nil, fmt.Errorf("onedrive store: chunk_size %d must be a multiple of %d (320 KiB)", chunkSize, UploadChunkUnit)
	}

	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	var baseSegments []string
	if acct == AccountBusiness {
		baseSegments = append([]string{"Apps", "BakGuard"}, splitNonEmptyPath(prefix)...)
	} else {
		baseSegments = splitNonEmptyPath(prefix)
	}

	return &APIStore{
		name:                  storeName,
		prefix:                prefix,
		accountType:           acct,
		oauth:                 oauthCfg,
		baseURL:               strings.TrimSuffix(baseU.String(), "/"),
		baseSegments:          baseSegments,
		simpleUploadThreshold: threshold,
		chunkSize:             chunkSize,
		client:                client,
		now:                   nowFn,
	}, nil
}

// Name returns the configured store name.
func (s *APIStore) Name() string {
	return s.name
}

// Type returns "onedrive".
func (s *APIStore) Type() string {
	return apiStoreType
}

// Put writes r to key, using simple PUT for known sizes <= SimpleUploadThreshold
// and Microsoft Graph upload sessions otherwise.
func (s *APIStore) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("onedrive store: nil reader for key %q", key)
	}
	if err := store.ValidateKey(key); err != nil {
		return err
	}

	if size >= 0 && size <= s.simpleUploadThreshold {
		payload, err := readExactBytes(r, size)
		if err != nil {
			return fmt.Errorf("onedrive store: read payload for %q: %w", key, err)
		}
		return s.putSimple(ctx, key, payload)
	}

	if size < 0 {
		return s.putUnknownSize(ctx, key, r)
	}

	uploadURL, err := s.createUploadSession(ctx, key)
	if err != nil {
		return err
	}
	return s.uploadSessionChunks(ctx, key, uploadURL, r, size)
}

func (s *APIStore) putUnknownSize(ctx context.Context, key string, r io.Reader) error {
	tmp, err := os.CreateTemp("", "bakguard-onedrive-upload-*")
	if err != nil {
		return fmt.Errorf("onedrive store: create spool file for %q: %w", key, err)
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return fmt.Errorf("onedrive store: chmod spool file for %q: %w", key, err)
	}

	totalSize, err := io.Copy(tmp, r)
	if err != nil {
		return fmt.Errorf("onedrive store: spool payload for %q: %w", key, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if totalSize == 0 {
		// Microsoft Graph upload sessions require positive total size for Content-Range.
		return s.putSimple(ctx, key, nil)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("onedrive store: rewind spool file for %q: %w", key, err)
	}

	uploadURL, err := s.createUploadSession(ctx, key)
	if err != nil {
		return err
	}
	return s.uploadSessionChunks(ctx, key, uploadURL, tmp, totalSize)
}

func (s *APIStore) putSimple(ctx context.Context, key string, payload []byte) error {
	target := s.itemURL(key, "/content", "")
	resp, tok, err := s.doAuthRequest(ctx, func(token string) (*http.Request, error) {
		var body io.Reader = http.NoBody
		if len(payload) > 0 {
			body = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, target, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/octet-stream")
		req.ContentLength = int64(len(payload))
		return req, nil
	})
	if err != nil {
		return fmt.Errorf("onedrive store: put %q: %w", key, err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return s.statusError("put", key, resp, tok)
	}
	return nil
}

func (s *APIStore) createUploadSession(ctx context.Context, key string) (string, error) {
	reqPayload := map[string]any{
		"item": map[string]any{
			"@microsoft.graph.conflictBehavior": "replace",
		},
	}
	rawBody, err := json.Marshal(reqPayload)
	if err != nil {
		return "", fmt.Errorf("onedrive store: marshal upload session body: %w", err)
	}

	target := s.itemURL(key, "/createUploadSession", "")
	resp, tok, err := s.doAuthRequest(ctx, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(rawBody))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json; charset=UTF-8")
		req.ContentLength = int64(len(rawBody))
		return req, nil
	})
	if err != nil {
		return "", fmt.Errorf("onedrive store: create upload session %q: %w", key, err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", s.statusError("create upload session", key, resp, tok)
	}

	var out struct {
		UploadURL string `json:"uploadUrl"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("onedrive store: decode upload session response for %q: %w", key, err)
	}
	uploadURL := strings.TrimSpace(out.UploadURL)
	if uploadURL == "" {
		return "", fmt.Errorf("onedrive store: create upload session %q returned empty uploadUrl", key)
	}
	if baseParsed, err := url.Parse(target); err == nil {
		if resolved, err := baseParsed.Parse(uploadURL); err == nil {
			uploadURL = resolved.String()
		}
	}
	if _, err := validateHTTPURL(uploadURL, "uploadUrl"); err != nil {
		return "", fmt.Errorf("onedrive store: invalid uploadUrl for %q: %s", key, redactText(err.Error(), uploadURL))
	}
	return uploadURL, nil
}

func (s *APIStore) uploadSessionChunks(ctx context.Context, key, uploadURL string, r io.Reader, totalSize int64) error {
	if totalSize <= 0 {
		return fmt.Errorf("onedrive store: upload session %q requires positive size (got %d)", key, totalSize)
	}

	buf := make([]byte, min(s.chunkSize, totalSize))
	var offset int64
	for offset < totalSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		toRead := min(s.chunkSize, totalSize-offset)
		if _, err := io.ReadFull(r, buf[:toRead]); err != nil {
			return fmt.Errorf("onedrive store: read chunk for %q: %w", key, err)
		}

		pos := 0
		for pos < int(toRead) {
			curStart := offset + int64(pos)
			sub := buf[pos:toRead]
			curEnd := curStart + int64(len(sub)) - 1
			contentRange := fmt.Sprintf("bytes %d-%d/%d", curStart, curEnd, totalSize)

			completed, nextStart, err := s.sendSessionChunk(ctx, key, uploadURL, sub, contentRange)
			if err != nil {
				return err
			}
			if completed {
				if curEnd+1 < totalSize {
					return fmt.Errorf("onedrive store: upload session %q completed prematurely at %d/%d", key, curEnd+1, totalSize)
				}
				return nil
			}
			if curEnd+1 == totalSize {
				return fmt.Errorf("onedrive store: upload session %q did not complete on final chunk", key)
			}

			switch {
			case nextStart < 0:
				pos = int(toRead)
			case nextStart <= curStart || nextStart > offset+toRead:
				return fmt.Errorf("onedrive store: invalid upload session nextExpectedRanges start %d for chunk [%d-%d]", nextStart, curStart, curEnd)
			default:
				pos = int(nextStart - offset)
			}
		}
		offset += toRead
	}
	return fmt.Errorf("onedrive store: upload session %q remained incomplete after %d bytes", key, totalSize)
}

func (s *APIStore) sendSessionChunk(ctx context.Context, key, uploadURL string, chunk []byte, contentRange string) (completed bool, nextExpectedStart int64, err error) {
	// Pre-authenticated uploadUrl MUST NOT carry the Graph Authorization header.
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, uploadURL, bytes.NewReader(chunk))
	if err != nil {
		return false, -1, fmt.Errorf("onedrive store: build chunk request %q: %w", key, s.redactErr(err, "", uploadURL))
	}
	req.Header.Set("Content-Range", contentRange)
	req.ContentLength = int64(len(chunk))

	resp, err := s.client.Do(req)
	if err != nil {
		return false, -1, fmt.Errorf("onedrive store: upload chunk %q: %w", key, s.redactErr(err, "", uploadURL))
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated {
		return true, -1, nil
	}
	if resp.StatusCode == http.StatusAccepted {
		var body struct {
			NextExpectedRanges []string `json:"nextExpectedRanges"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body) == nil && len(body.NextExpectedRanges) > 0 {
			if start, ok := parseNextExpectedRangeStart(body.NextExpectedRanges[0]); ok {
				return false, start, nil
			}
		}
		return false, -1, nil
	}
	return false, -1, s.statusError("upload chunk", key, resp, "", uploadURL)
}

// Get opens key for reading, returning store.ErrNotFound if it does not exist.
func (s *APIStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidateKey(key); err != nil {
		return nil, err
	}

	target := s.itemURL(key, "/content", "")
	resp, tok, err := s.doAuthRequestWithClient(ctx, s.redirectStrippingClient(), func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		return req, nil
	})
	if err != nil {
		return nil, fmt.Errorf("onedrive store: get %q: %w", key, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		drainAndClose(resp.Body)
		return nil, fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var extra []string
		if resp.Request != nil && resp.Request.URL != nil && resp.Request.URL.RawQuery != "" {
			extra = append(extra, resp.Request.URL.String(), resp.Request.URL.RawQuery)
		}
		err := s.statusError("get", key, resp, tok, extra...)
		drainAndClose(resp.Body)
		return nil, err
	}
	return resp.Body, nil
}

// Stat retrieves metadata for key, returning store.ErrNotFound if it does not exist or is a folder.
func (s *APIStore) Stat(ctx context.Context, key string) (store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return store.ObjectInfo{}, err
	}
	if err := store.ValidateKey(key); err != nil {
		return store.ObjectInfo{}, err
	}

	target := s.itemURL(key, "", "$select="+url.QueryEscape(itemSelectFields))
	resp, tok, err := s.doAuthRequest(ctx, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		return req, nil
	})
	if err != nil {
		return store.ObjectInfo{}, fmt.Errorf("onedrive store: stat %q: %w", key, err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusNotFound {
		return store.ObjectInfo{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return store.ObjectInfo{}, s.statusError("stat", key, resp, tok)
	}

	var item graphDriveItem
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&item); err != nil {
		return store.ObjectInfo{}, fmt.Errorf("onedrive store: decode stat %q: %w", key, err)
	}
	if hasJSONObject(item.Folder) && !hasJSONObject(item.File) {
		return store.ObjectInfo{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	return s.toObjectInfo(key, item), nil
}

// List recursively walks OneDrive folders under root/prefix, returning sorted
// ObjectInfo entries with normalized "/" keys.
func (s *APIStore) List(ctx context.Context, prefix string) ([]store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidatePrefix(prefix); err != nil {
		return nil, err
	}

	startRel := startDirForPrefix(prefix)
	queue := []string{startRel}
	visited := make(map[string]bool)
	var out []store.ObjectInfo

	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		curRel := queue[0]
		queue = queue[1:]
		if visited[curRel] {
			continue
		}
		visited[curRel] = true

		children, err := s.listDirChildren(ctx, curRel)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				if curRel == startRel {
					return nil, nil
				}
				continue
			}
			return nil, fmt.Errorf("onedrive store: list %q: %w", prefix, err)
		}

		for _, child := range children {
			if child.Name == "" || child.Name == "." || child.Name == ".." || strings.ContainsAny(child.Name, "/\\\x00") {
				continue
			}
			relKey := child.Name
			if curRel != "" {
				relKey = curRel + "/" + child.Name
			}
			if hasJSONObject(child.Folder) && !hasJSONObject(child.File) {
				if local.DirMayMatchPrefix(relKey, prefix) && !visited[relKey] {
					queue = append(queue, relKey)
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

func (s *APIStore) listDirChildren(ctx context.Context, relDir string) ([]graphDriveItem, error) {
	nextURL := s.itemURL(relDir, "/children", "$select="+url.QueryEscape(itemSelectFields))
	var all []graphDriveItem

	for nextURL != "" {
		curURL := nextURL
		resp, tok, err := s.doAuthRequest(ctx, func(token string) (*http.Request, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, curURL, nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Authorization", "Bearer "+token)
			return req, nil
		})
		if err != nil {
			return nil, err
		}

		if resp.StatusCode == http.StatusNotFound {
			drainAndClose(resp.Body)
			return nil, store.ErrNotFound
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			err := s.statusError("list children", relDir, resp, tok)
			drainAndClose(resp.Body)
			return nil, err
		}

		var page struct {
			NextLink string           `json:"@odata.nextLink"`
			Value    []graphDriveItem `json:"value"`
		}
		decErr := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&page)
		drainAndClose(resp.Body)
		if decErr != nil {
			return nil, fmt.Errorf("decode children response: %w", decErr)
		}

		all = append(all, page.Value...)
		next := strings.TrimSpace(page.NextLink)
		if next != "" {
			validated, err := resolveNextLinkURL(s.baseURL, curURL, next)
			if err != nil {
				return nil, err
			}
			next = validated
		}
		nextURL = next
	}
	return all, nil
}

// Delete removes key from OneDrive, returning store.ErrNotFound if it does not exist.
func (s *APIStore) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := store.ValidateKey(key); err != nil {
		return err
	}

	target := s.itemURL(key, "", "")
	resp, tok, err := s.doAuthRequest(ctx, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		return req, nil
	})
	if err != nil {
		return fmt.Errorf("onedrive store: delete %q: %w", key, err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return s.statusError("delete", key, resp, tok)
	}
	return nil
}

// Ping verifies OAuth token availability/refresh and Microsoft Graph API reachability.
func (s *APIStore) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	target := s.baseURL + "/me/drive/special/approot?$select=id"
	if s.accountType == AccountBusiness {
		target = s.baseURL + "/me/drive/root?$select=id"
	}

	resp, tok, err := s.doAuthRequest(ctx, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		return req, nil
	})
	if err != nil {
		return fmt.Errorf("onedrive store: ping: %w", err)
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
			return "", errors.New("onedrive store: no OAuth token loaded and token_file is empty")
		}
		tok, err := LoadToken(s.oauth.TokenFile)
		if err != nil {
			return "", fmt.Errorf("onedrive store: %w", err)
		}
		s.token = tok
	}

	if s.token.Valid(s.now()) {
		return s.token.AccessToken, nil
	}

	if strings.TrimSpace(s.token.RefreshToken) == "" {
		return "", errors.New("onedrive store: access token expired and no refresh_token is available")
	}

	refreshed, err := refreshTokenAt(ctx, s.oauth, s.token.RefreshToken, s.now, s.token.AccessToken)
	if err != nil {
		return "", fmt.Errorf("onedrive store: refresh token: %w", err)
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
			return "", fmt.Errorf("onedrive store: %w", err)
		}
		s.token = tok
	}
	if s.token == nil {
		return "", errors.New("onedrive store: unauthorized and no OAuth token available")
	}
	if s.token.AccessToken != failedToken && s.token.Valid(s.now()) {
		return s.token.AccessToken, nil
	}
	if strings.TrimSpace(s.token.RefreshToken) == "" {
		return "", errors.New("onedrive store: unauthorized and no refresh_token is available")
	}

	refreshed, err := refreshTokenAt(ctx, s.oauth, s.token.RefreshToken, s.now, s.token.AccessToken, failedToken)
	if err != nil {
		return "", fmt.Errorf("onedrive store: refresh token after 401: %w", err)
	}
	s.token = refreshed
	return s.token.AccessToken, nil
}

func (s *APIStore) doAuthRequest(ctx context.Context, buildReq func(token string) (*http.Request, error)) (*http.Response, string, error) {
	return s.doAuthRequestWithClient(ctx, s.client, buildReq)
}

func (s *APIStore) doAuthRequestWithClient(ctx context.Context, client *http.Client, buildReq func(token string) (*http.Request, error)) (*http.Response, string, error) {
	token, err := s.getAccessToken(ctx)
	if err != nil {
		return nil, "", err
	}

	for attempt := range 2 {
		req, err := buildReq(token)
		if err != nil {
			return nil, token, s.redactErr(err, token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, token, s.redactErr(err, token)
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			drainAndClose(resp.Body)
			nextTok, refreshErr := s.refreshOnUnauthorized(ctx, token)
			if refreshErr != nil {
				return nil, token, refreshErr
			}
			token = nextTok
			continue
		}
		return resp, token, nil
	}
	return nil, token, errors.New("onedrive store: unexpected auth retry exhaustion")
}

func (s *APIStore) redirectStrippingClient() *http.Client {
	cp := *s.client
	origCheck := cp.CheckRedirect
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		// Pre-authenticated Microsoft Graph download URLs must not receive Bearer tokens.
		req.Header.Del("Authorization")
		if origCheck != nil {
			return origCheck(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &cp
}

func (s *APIStore) driveRootPrefix() string {
	if s.accountType == AccountBusiness {
		return s.baseURL + "/me/drive/root"
	}
	return s.baseURL + "/me/drive/special/approot"
}

func (s *APIStore) itemURL(relPath, action, rawQuery string) string {
	segs := make([]string, 0, len(s.baseSegments)+4)
	segs = append(segs, s.baseSegments...)
	segs = append(segs, splitNonEmptyPath(relPath)...)

	var u string
	if len(segs) == 0 {
		u = s.driveRootPrefix()
	} else {
		u = s.driveRootPrefix() + ":/" + escapeGraphSegments(segs) + ":"
	}
	if action != "" {
		u += action
	}
	if rawQuery != "" {
		u += "?" + rawQuery
	}
	return u
}

func (s *APIStore) toObjectInfo(key string, item graphDriveItem) store.ObjectInfo {
	modTime := s.now().UTC()
	if strings.TrimSpace(item.LastModifiedDateTime) != "" {
		if parsed, err := parseGraphTime(item.LastModifiedDateTime); err == nil {
			modTime = parsed
		}
	}
	return store.ObjectInfo{
		Key:     key,
		Size:    item.Size,
		ModTime: modTime,
		ETag:    item.ETag,
	}
}

func (s *APIStore) statusError(op, key string, resp *http.Response, activeToken string, extraSecrets ...string) error {
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	msg := strings.TrimSpace(string(bytes.TrimSpace(snippet)))
	msg = s.redactString(msg, activeToken, extraSecrets...)
	if key != "" {
		if msg != "" {
			return fmt.Errorf("onedrive store: %s %q: HTTP %d: %s", op, key, resp.StatusCode, msg)
		}
		return fmt.Errorf("onedrive store: %s %q: HTTP %d", op, key, resp.StatusCode)
	}
	if msg != "" {
		return fmt.Errorf("onedrive store: %s: HTTP %d: %s", op, resp.StatusCode, msg)
	}
	return fmt.Errorf("onedrive store: %s: HTTP %d", op, resp.StatusCode)
}

func (s *APIStore) redactErr(err error, activeToken string, extraSecrets ...string) error {
	if err == nil {
		return nil
	}
	secrets := make([]string, 0, len(extraSecrets)+3)
	secrets = append(secrets, extraSecrets...)

	var uerr *url.Error
	if errors.As(err, &uerr) && uerr != nil && uerr.URL != "" {
		if parsed, parseErr := url.Parse(uerr.URL); parseErr == nil {
			if parsed.RawQuery != "" {
				secrets = append(secrets, uerr.URL, parsed.RawQuery)
			}
			if parsed.User != nil {
				if pass, ok := parsed.User.Password(); ok && pass != "" {
					secrets = append(secrets, pass)
				}
			}
		}
		uerr.URL = stripURLQueryAndUser(uerr.URL)
	}

	orig := err.Error()
	redacted := s.redactString(orig, activeToken, secrets...)
	if redacted == orig {
		return err
	}
	return errors.New(redacted)
}

func (s *APIStore) redactString(text, activeToken string, extraSecrets ...string) string {
	if text == "" {
		return text
	}
	secrets := make([]string, 0, len(extraSecrets)+3)
	secrets = append(secrets, extraSecrets...)
	if activeToken != "" {
		secrets = append(secrets, activeToken)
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

func stripURLQueryAndUser(raw string) string {
	if raw == "" {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		if idx := strings.IndexByte(raw, '?'); idx >= 0 {
			return raw[:idx]
		}
		return raw
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	return u.String()
}

type graphDriveItem struct {
	ID                   string          `json:"id"`
	Name                 string          `json:"name"`
	Size                 int64           `json:"size"`
	LastModifiedDateTime string          `json:"lastModifiedDateTime"`
	ETag                 string          `json:"eTag"`
	File                 json.RawMessage `json:"file"`
	Folder               json.RawMessage `json:"folder"`
}

func splitNonEmptyPath(p string) []string {
	trimmed := strings.Trim(strings.TrimSpace(p), "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

func escapeGraphSegments(segs []string) string {
	escaped := make([]string, len(segs))
	for i, seg := range segs {
		part := url.PathEscape(seg)
		part = strings.ReplaceAll(part, ":", "%3A")
		escaped[i] = part
	}
	return strings.Join(escaped, "/")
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

func parseGraphTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp %q", raw)
}

func parseNextExpectedRangeStart(rangeStr string) (int64, bool) {
	startStr, _, ok := strings.Cut(strings.TrimSpace(rangeStr), "-")
	if !ok {
		return -1, false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(startStr), 10, 64)
	if err != nil || start < 0 {
		return -1, false
	}
	return start, true
}

func hasJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	return trimmed[0] == '{'
}

func resolveNextLinkURL(baseURL, curURL, rawNext string) (string, error) {
	baseU, err := url.Parse(baseURL)
	if err != nil {
		return "", fmt.Errorf("parse base url: %w", err)
	}
	curU, err := url.Parse(curURL)
	if err != nil {
		return "", fmt.Errorf("parse current url: %w", err)
	}
	resolved, err := curU.Parse(rawNext)
	if err != nil {
		return "", fmt.Errorf("invalid @odata.nextLink: %w", err)
	}
	if resolved.User != nil {
		return "", errors.New("@odata.nextLink must not contain userinfo")
	}
	baseScheme := strings.ToLower(baseU.Scheme)
	nextScheme := strings.ToLower(resolved.Scheme)
	if (nextScheme != "http" && nextScheme != "https") || resolved.Host == "" {
		return "", fmt.Errorf("invalid @odata.nextLink scheme or host: %s", stripURLQueryAndUser(resolved.String()))
	}
	if baseScheme == "https" && nextScheme != "https" {
		return "", fmt.Errorf("@odata.nextLink scheme %q cannot downgrade from %q", nextScheme, baseScheme)
	}
	if nextScheme != baseScheme || !strings.EqualFold(canonicalOriginHost(resolved), canonicalOriginHost(baseU)) {
		return "", fmt.Errorf("@odata.nextLink origin %s://%s does not match %s://%s", nextScheme, resolved.Host, baseScheme, baseU.Host)
	}
	return resolved.String(), nil
}

func canonicalOriginHost(u *url.URL) string {
	host := strings.ToLower(u.Host)
	switch strings.ToLower(u.Scheme) {
	case "https":
		return strings.TrimSuffix(host, ":443")
	case "http":
		return strings.TrimSuffix(host, ":80")
	default:
		return host
	}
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
