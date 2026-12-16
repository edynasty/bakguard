package onedrive_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/onedrive"
	"github.com/edynasty/bakguard/internal/store/storetest"
)

type mockGraphItem struct {
	Data         []byte
	ModifiedTime time.Time
	ETag         string
}

type mockGraphUploadSession struct {
	Path      string
	Buf       bytes.Buffer
	TotalSize int64
}

type mockGraphServer struct {
	t *testing.T

	mu            sync.Mutex
	items         map[string]*mockGraphItem // normalized path relative to drive root (e.g., "repo.json" or "Apps/BakGuard/repo.json")
	uploads       map[string]*mockGraphUploadSession
	nextUpload    int
	nextItemID    int
	itemIDs       map[string]string
	validTokens   map[string]bool
	listPageSize  int
	redirectGet   bool
	pingHits      atomic.Int64
	simplePutHits atomic.Int64
	sessionHits   atomic.Int64
	chunkPutHits  atomic.Int64
	auth401Count  atomic.Int64
	sasAuthSawHdr atomic.Int64
	dlAuthSawHdr  atomic.Int64

	srv       *httptest.Server
	uploadSrv *httptest.Server
}

func newMockGraphServer(t *testing.T, initialToken string) *mockGraphServer {
	t.Helper()
	m := &mockGraphServer{
		t:           t,
		items:       make(map[string]*mockGraphItem),
		uploads:     make(map[string]*mockGraphUploadSession),
		itemIDs:     make(map[string]string),
		validTokens: map[string]bool{initialToken: true},
	}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handleAPI))
	m.uploadSrv = httptest.NewServer(http.HandlerFunc(m.handleUploadHost))
	t.Cleanup(m.srv.Close)
	t.Cleanup(m.uploadSrv.Close)
	return m
}

func (m *mockGraphServer) baseURL() string {
	return m.srv.URL + "/v1.0"
}

func (m *mockGraphServer) setValidToken(tok string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.validTokens = map[string]bool{tok: true}
}

func (m *mockGraphServer) checkAuth(r *http.Request) bool {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return false
	}
	tok := strings.TrimPrefix(auth, "Bearer ")
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.validTokens[tok]
}

func (m *mockGraphServer) handleUploadHost(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "" {
		m.sasAuthSawHdr.Add(1)
		writeGraphJSON(w, http.StatusUnauthorized, map[string]any{
			"error": map[string]any{"code": "InvalidAuthenticationToken", "message": "Authorization header must not be sent to uploadUrl"},
		})
		return
	}
	if strings.HasPrefix(r.URL.Path, "/upload-session/") && r.Method == http.MethodPut {
		sessID := strings.TrimPrefix(r.URL.Path, "/upload-session/")
		m.handleSessionChunk(w, r, sessID)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/preauth-download/") && r.Method == http.MethodGet {
		if r.Header.Get("Authorization") != "" {
			m.dlAuthSawHdr.Add(1)
			writeGraphJSON(w, http.StatusUnauthorized, map[string]any{
				"error": map[string]any{"code": "InvalidAuthenticationToken", "message": "Authorization header must not be sent to preauth download URL"},
			})
			return
		}
		rel := strings.TrimPrefix(r.URL.EscapedPath(), "/preauth-download/")
		decoded, err := url.PathUnescape(rel)
		if err != nil {
			http.Error(w, "bad path", http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		it, ok := m.items[decoded]
		var data []byte
		if ok {
			data = slices.Clone(it.Data)
		}
		m.mu.Unlock()
		if !ok {
			writeGraphJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": "itemNotFound"}})
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}
	http.NotFound(w, r)
}

func (m *mockGraphServer) handleAPI(w http.ResponseWriter, r *http.Request) {
	if !m.checkAuth(r) {
		m.auth401Count.Add(1)
		writeGraphJSON(w, http.StatusUnauthorized, map[string]any{
			"error": map[string]any{"code": "InvalidAuthenticationToken", "message": "Access token expired"},
		})
		return
	}

	escPath := r.URL.EscapedPath()
	switch {
	case escPath == "/v1.0/me/drive/special/approot" && r.Method == http.MethodGet:
		m.pingHits.Add(1)
		writeGraphJSON(w, http.StatusOK, map[string]any{
			"id":   "approot-id",
			"name": "BakGuard",
			"folder": map[string]any{
				"childCount": 0,
			},
		})
	case escPath == "/v1.0/me/drive/root" && r.Method == http.MethodGet:
		m.pingHits.Add(1)
		writeGraphJSON(w, http.StatusOK, map[string]any{
			"id":   "drive-root-id",
			"name": "root",
			"folder": map[string]any{
				"childCount": 0,
			},
		})
	case escPath == "/v1.0/me/drive/special/approot/children" && r.Method == http.MethodGet:
		m.handleChildren(w, r, "approot", "")
	case strings.HasPrefix(escPath, "/v1.0/me/drive/special/approot:/"):
		m.handleDrivePath(w, r, "approot", strings.TrimPrefix(escPath, "/v1.0/me/drive/special/approot:/"))
	case strings.HasPrefix(escPath, "/v1.0/me/drive/root:/"):
		m.handleDrivePath(w, r, "root", strings.TrimPrefix(escPath, "/v1.0/me/drive/root:/"))
	default:
		writeGraphJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": "itemNotFound", "message": "unmatched path " + escPath}})
	}
}

func (m *mockGraphServer) handleDrivePath(w http.ResponseWriter, r *http.Request, scopePrefix, rest string) {
	// Expected forms:
	// - <encodedRel>:/content
	// - <encodedRel>:/createUploadSession
	// - <encodedRel>:/children
	// - <encodedRel>:
	// - <encodedRel>
	var (
		rawItemPath string
		action      string
	)
	if idx := strings.Index(rest, ":/"); idx >= 0 {
		rawItemPath = rest[:idx]
		action = rest[idx+1:] // starts with "/"
	} else {
		rawItemPath = strings.TrimSuffix(rest, ":")
	}

	relPath, err := unescapeSlashPath(rawItemPath)
	if err != nil {
		http.Error(w, "invalid path escaping: "+err.Error(), http.StatusBadRequest)
		return
	}
	key := scopePrefix + "/" + relPath
	if relPath == "" {
		key = scopePrefix
	}

	switch action {
	case "/content":
		switch r.Method {
		case http.MethodPut:
			m.simplePutHits.Add(1)
			payload, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			it, created := m.putObject(key, payload)
			code := http.StatusOK
			if created {
				code = http.StatusCreated
			}
			writeGraphJSON(w, code, m.itemJSON(key, pathBase(relPath), it))
		case http.MethodGet:
			m.mu.Lock()
			it, ok := m.items[key]
			var data []byte
			if ok {
				data = slices.Clone(it.Data)
			}
			m.mu.Unlock()
			if !ok {
				writeGraphJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": "itemNotFound"}})
				return
			}
			if m.redirectGet {
				http.Redirect(w, r, m.uploadSrv.URL+"/preauth-download/"+escapeSlashPath(key), http.StatusFound)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	case "/createUploadSession":
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var reqBody struct {
			Item struct {
				ConflictBehavior string `json:"@microsoft.graph.conflictBehavior"`
			} `json:"item"`
		}
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
			http.Error(w, "bad json: "+err.Error(), http.StatusBadRequest)
			return
		}
		if reqBody.Item.ConflictBehavior != "replace" {
			http.Error(w, "expected conflictBehavior=replace", http.StatusBadRequest)
			return
		}
		m.sessionHits.Add(1)
		m.mu.Lock()
		m.nextUpload++
		sessID := fmt.Sprintf("od-sess-%06d", m.nextUpload)
		m.uploads[sessID] = &mockGraphUploadSession{
			Path:      key,
			TotalSize: -1,
		}
		m.mu.Unlock()
		writeGraphJSON(w, http.StatusOK, map[string]any{
			"uploadUrl":          m.uploadSrv.URL + "/upload-session/" + sessID,
			"expirationDateTime": time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		})
	case "/children":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		m.handleChildren(w, r, scopePrefix, relPath)
	case "":
		switch r.Method {
		case http.MethodGet:
			m.mu.Lock()
			it, ok := m.items[key]
			isDir := m.hasChildPrefixLocked(key)
			m.mu.Unlock()
			if ok {
				writeGraphJSON(w, http.StatusOK, m.itemJSON(key, pathBase(relPath), it))
				return
			}
			if isDir {
				writeGraphJSON(w, http.StatusOK, map[string]any{
					"id":                   "dir-" + key,
					"name":                 pathBase(relPath),
					"lastModifiedDateTime": time.Now().UTC().Format(time.RFC3339Nano),
					"folder":               map[string]any{"childCount": 1},
				})
				return
			}
			writeGraphJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": "itemNotFound"}})
		case http.MethodDelete:
			m.mu.Lock()
			_, ok := m.items[key]
			if ok {
				delete(m.items, key)
			}
			m.mu.Unlock()
			if !ok {
				writeGraphJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": "itemNotFound"}})
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	default:
		writeGraphJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": "itemNotFound"}})
	}
}

func (m *mockGraphServer) handleSessionChunk(w http.ResponseWriter, r *http.Request, sessID string) {
	m.chunkPutHits.Add(1)
	chunk, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	cr := r.Header.Get("Content-Range")
	start, end, total, err := parseGraphContentRange(cr)
	if err != nil {
		http.Error(w, "invalid Content-Range "+cr+": "+err.Error(), http.StatusBadRequest)
		return
	}
	if total <= 0 {
		http.Error(w, "Graph upload session requires positive total size", http.StatusBadRequest)
		return
	}
	if end-start+1 != int64(len(chunk)) {
		http.Error(w, "chunk length mismatch", http.StatusBadRequest)
		return
	}

	m.mu.Lock()
	sess, ok := m.uploads[sessID]
	if !ok {
		m.mu.Unlock()
		writeGraphJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": "uploadSessionNotFound"}})
		return
	}
	if start != int64(sess.Buf.Len()) {
		m.mu.Unlock()
		http.Error(w, fmt.Sprintf("unexpected start %d, want %d", start, sess.Buf.Len()), http.StatusRequestedRangeNotSatisfiable)
		return
	}
	if sess.TotalSize < 0 {
		sess.TotalSize = total
	} else if sess.TotalSize != total {
		m.mu.Unlock()
		http.Error(w, "inconsistent total size in Content-Range", http.StatusBadRequest)
		return
	}
	// Microsoft Graph requires intermediate chunks (not reaching total) to be multiples of 320 KiB.
	isFinal := end+1 == total
	if !isFinal && int64(len(chunk))%(320*1024) != 0 {
		m.mu.Unlock()
		http.Error(w, fmt.Sprintf("non-final chunk size %d is not a multiple of 320 KiB", len(chunk)), http.StatusBadRequest)
		return
	}
	sess.Buf.Write(chunk)
	if !isFinal {
		nextStart := int64(sess.Buf.Len())
		m.mu.Unlock()
		writeGraphJSON(w, http.StatusAccepted, map[string]any{
			"expirationDateTime": time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
			"nextExpectedRanges": []string{fmt.Sprintf("%d-%d", nextStart, total-1)},
		})
		return
	}
	targetPath := sess.Path
	payload := slices.Clone(sess.Buf.Bytes())
	delete(m.uploads, sessID)
	m.mu.Unlock()

	it, created := m.putObject(targetPath, payload)
	code := http.StatusOK
	if created {
		code = http.StatusCreated
	}
	writeGraphJSON(w, code, m.itemJSON(targetPath, pathBase(targetPath), it))
}

func (m *mockGraphServer) handleChildren(w http.ResponseWriter, r *http.Request, scopePrefix, relDir string) {
	dirKey := scopePrefix
	if relDir != "" {
		dirKey = scopePrefix + "/" + relDir
	}

	m.mu.Lock()
	var childEntries []map[string]any
	childDirs := make(map[string]int)
	existsRoot := dirKey == "approot"

	prefix := dirKey + "/"
	for fullKey, it := range m.items {
		if !strings.HasPrefix(fullKey, prefix) {
			continue
		}
		existsRoot = true
		rem := strings.TrimPrefix(fullKey, prefix)
		if rem == "" {
			continue
		}
		if slash := strings.IndexByte(rem, '/'); slash >= 0 {
			dirName := rem[:slash]
			childDirs[dirName]++
		} else {
			childEntries = append(childEntries, m.itemJSON(fullKey, rem, it))
		}
	}
	dirNames := make([]string, 0, len(childDirs))
	for d := range childDirs {
		dirNames = append(dirNames, d)
	}
	sort.Strings(dirNames)
	for _, d := range dirNames {
		childEntries = append(childEntries, map[string]any{
			"id":                   "dir-" + dirKey + "/" + d,
			"name":                 d,
			"lastModifiedDateTime": time.Now().UTC().Format(time.RFC3339Nano),
			"folder":               map[string]any{"childCount": childDirs[d]},
		})
	}
	m.mu.Unlock()

	if !existsRoot {
		writeGraphJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": "itemNotFound"}})
		return
	}

	sort.Slice(childEntries, func(i, j int) bool {
		return childEntries[i]["name"].(string) < childEntries[j]["name"].(string)
	})

	start := 0
	if st := r.URL.Query().Get("$skiptoken"); st != "" {
		if parsed, err := strconv.Atoi(st); err == nil && parsed >= 0 {
			start = parsed
		}
	}
	if start > len(childEntries) {
		start = len(childEntries)
	}
	limit := len(childEntries)
	if m.listPageSize > 0 && start+m.listPageSize < limit {
		limit = start + m.listPageSize
	}
	page := childEntries[start:limit]
	resp := map[string]any{
		"value": page,
	}
	if limit < len(childEntries) {
		u := *r.URL
		u.Scheme = "http"
		u.Host = r.Host
		q := u.Query()
		q.Set("$skiptoken", strconv.Itoa(limit))
		u.RawQuery = q.Encode()
		resp["@odata.nextLink"] = u.String()
	}
	writeGraphJSON(w, http.StatusOK, resp)
}

func (m *mockGraphServer) putObject(key string, payload []byte) (*mockGraphItem, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, existed := m.items[key]
	if _, ok := m.itemIDs[key]; !ok {
		m.nextItemID++
		m.itemIDs[key] = fmt.Sprintf("od-item-%06d", m.nextItemID)
	}
	sum := sha256.Sum256(payload)
	it := &mockGraphItem{
		Data:         slices.Clone(payload),
		ModifiedTime: time.Now().UTC(),
		ETag:         `"` + hex.EncodeToString(sum[:8]) + `"`,
	}
	m.items[key] = it
	return it, !existed
}

func (m *mockGraphServer) itemJSON(key, name string, it *mockGraphItem) map[string]any {
	id := m.itemIDs[key]
	if id == "" {
		id = "od-item-" + name
	}
	return map[string]any{
		"id":                   id,
		"name":                 name,
		"size":                 len(it.Data),
		"lastModifiedDateTime": it.ModifiedTime.UTC().Format(time.RFC3339Nano),
		"eTag":                 it.ETag,
		"file": map[string]any{
			"mimeType": "application/octet-stream",
		},
	}
}

func (m *mockGraphServer) hasChildPrefixLocked(key string) bool {
	prefix := key + "/"
	for k := range m.items {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

func (m *mockGraphServer) hasKey(fullKey string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.items[fullKey]
	return ok
}

func pathBase(p string) string {
	if idx := strings.LastIndexByte(p, '/'); idx >= 0 {
		return p[idx+1:]
	}
	return p
}

func escapeSlashPath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

func unescapeSlashPath(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		u, err := url.PathUnescape(s)
		if err != nil {
			return "", err
		}
		segs[i] = u
	}
	return strings.Join(segs, "/"), nil
}

func parseGraphContentRange(cr string) (start, end, total int64, err error) {
	if !strings.HasPrefix(cr, "bytes ") {
		return 0, 0, 0, fmt.Errorf("missing bytes prefix")
	}
	rest := strings.TrimPrefix(cr, "bytes ")
	rangePart, totalPart, ok := strings.Cut(rest, "/")
	if !ok {
		return 0, 0, 0, fmt.Errorf("missing slash")
	}
	startStr, endStr, ok := strings.Cut(rangePart, "-")
	if !ok {
		return 0, 0, 0, fmt.Errorf("missing dash")
	}
	start, err = strconv.ParseInt(startStr, 10, 64)
	if err != nil {
		return 0, 0, 0, err
	}
	end, err = strconv.ParseInt(endStr, 10, 64)
	if err != nil {
		return 0, 0, 0, err
	}
	total, err = strconv.ParseInt(totalPart, 10, 64)
	if err != nil {
		return 0, 0, 0, err
	}
	return start, end, total, nil
}

func writeGraphJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func jsonHTTPResp(code int, v any) *http.Response {
	b, _ := json.Marshal(v)
	return &http.Response{
		StatusCode: code,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(b)),
	}
}

func TestOneDriveDeviceCodeLoginAndRefresh(t *testing.T) {
	const (
		clientID     = "od-client-id-1234"
		deviceCode   = "secret-device-code-999"
		userCode     = "ABCD-EFGH"
		verifyURI    = "https://microsoft.com/devicelogin"
		initAccess   = "od-access-secret-initial"
		initRefresh  = "od-refresh-secret-xyz"
		refreshedAcc = "od-access-secret-refreshed"
	)

	var (
		mu              sync.Mutex
		tokenPolls      int
		refreshCalls    int
		omitRefreshResp bool
		sleepDurations  []time.Duration
		gotScope        string
		gotMessage      string
		gotUserCode     string
		gotVerifyURI    string
	)

	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/consumers/oauth2/v2.0/devicecode":
			if got := r.Form.Get("client_id"); got != clientID {
				t.Errorf("devicecode client_id = %q, want %q", got, clientID)
			}
			mu.Lock()
			gotScope = r.Form.Get("scope")
			mu.Unlock()
			writeGraphJSON(w, http.StatusOK, map[string]any{
				"device_code":      deviceCode,
				"user_code":        userCode,
				"verification_uri": verifyURI,
				"expires_in":       900,
				"interval":         5,
				"message":          "To sign in, use a web browser to open " + verifyURI + " and enter code " + userCode,
			})
		case "/consumers/oauth2/v2.0/token":
			switch r.Form.Get("grant_type") {
			case "urn:ietf:params:oauth:grant-type:device_code":
				if got := r.Form.Get("client_id"); got != clientID {
					t.Errorf("poll client_id = %q, want %q", got, clientID)
				}
				if got := r.Form.Get("device_code"); got != deviceCode {
					t.Errorf("poll device_code = %q, want %q", got, deviceCode)
				}
				mu.Lock()
				tokenPolls++
				poll := tokenPolls
				mu.Unlock()
				switch poll {
				case 1:
					writeGraphJSON(w, http.StatusBadRequest, map[string]any{
						"error":             "authorization_pending",
						"error_description": "user has not yet authenticated",
					})
				case 2:
					writeGraphJSON(w, http.StatusBadRequest, map[string]any{
						"error":             "slow_down",
						"error_description": "polling too frequently",
					})
				default:
					writeGraphJSON(w, http.StatusOK, map[string]any{
						"access_token":  initAccess,
						"refresh_token": initRefresh,
						"token_type":    "Bearer",
						"scope":         "Files.ReadWrite.AppFolder offline_access",
						"expires_in":    3600,
					})
				}
			case "refresh_token":
				if got := r.Form.Get("refresh_token"); got != initRefresh {
					t.Errorf("refresh_token = %q, want %q", got, initRefresh)
				}
				mu.Lock()
				refreshCalls++
				omit := omitRefreshResp
				mu.Unlock()
				resp := map[string]any{
					"access_token": refreshedAcc,
					"token_type":   "Bearer",
					"expires_in":   3600,
				}
				if !omit {
					resp["refresh_token"] = initRefresh
				}
				writeGraphJSON(w, http.StatusOK, resp)
			default:
				writeGraphJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported_grant_type"})
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer oauthSrv.Close()

	tokenPath := filepath.Join(t.TempDir(), "creds", "onedrive.oauth.json")
	cfg := onedrive.OAuthConfig{
		ClientID:      clientID,
		AccountType:   onedrive.AccountPersonal,
		TokenFile:     tokenPath,
		DeviceCodeURL: oauthSrv.URL + "/consumers/oauth2/v2.0/devicecode",
		TokenURL:      oauthSrv.URL + "/consumers/oauth2/v2.0/token",
		Sleep: func(ctx context.Context, d time.Duration) error {
			mu.Lock()
			sleepDurations = append(sleepDurations, d)
			mu.Unlock()
			return ctx.Err()
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tok, err := onedrive.LoginDeviceCode(ctx, cfg, func(uc, uri, msg string) {
		mu.Lock()
		gotUserCode = uc
		gotVerifyURI = uri
		gotMessage = msg
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("LoginDeviceCode() error = %v", err)
	}
	if tok.AccessToken != initAccess || tok.RefreshToken != initRefresh {
		t.Fatalf("LoginDeviceCode() token mismatch: %+v", tok)
	}
	if gotScope != "Files.ReadWrite.AppFolder offline_access" {
		t.Fatalf("devicecode scope = %q, want Files.ReadWrite.AppFolder offline_access", gotScope)
	}
	if gotUserCode != userCode || gotVerifyURI != verifyURI || !strings.Contains(gotMessage, userCode) {
		t.Fatalf("notify callback got (%q, %q, %q)", gotUserCode, gotVerifyURI, gotMessage)
	}
	if len(sleepDurations) != 2 || sleepDurations[0] != 5*time.Second || sleepDurations[1] != 10*time.Second {
		t.Fatalf("sleepDurations = %v, want [5s 10s] (authorization_pending + slow_down +5s)", sleepDurations)
	}
	if !tok.Valid(time.Now()) {
		t.Fatal("freshly issued token should be valid")
	}
	if tok.Valid(tok.Expiry.Add(-30 * time.Second)) {
		t.Fatal("token within 60s skew must report Valid() == false")
	}

	fi, err := os.Stat(tokenPath)
	if err != nil {
		t.Fatalf("Stat(%q) error = %v", tokenPath, err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("token file perm = %o, want 0600", perm)
	}
	dirInfo, err := os.Stat(filepath.Dir(tokenPath))
	if err != nil {
		t.Fatalf("Stat(dir) error = %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("token dir perm = %o, want 0700", perm)
	}

	// Verify expired token on disk triggers transparent refresh on APIStore.Ping and preserves RefreshToken when omitted.
	mu.Lock()
	omitRefreshResp = true
	mu.Unlock()
	if err := onedrive.SaveToken(tokenPath, &onedrive.Token{
		AccessToken:  initAccess,
		RefreshToken: initRefresh,
		TokenType:    "Bearer",
		Scope:        "Files.ReadWrite.AppFolder offline_access",
		Expiry:       time.Now().Add(-5 * time.Minute),
	}); err != nil {
		t.Fatalf("SaveToken(expired) error = %v", err)
	}

	graphSrv := newMockGraphServer(t, refreshedAcc)
	st, err := onedrive.NewAPIStore("od-refresh", onedrive.APIConfig{
		OAuth:   cfg,
		BaseURL: graphSrv.baseURL(),
	})
	if err != nil {
		t.Fatalf("NewAPIStore() error = %v", err)
	}
	if err := st.Ping(ctx); err != nil {
		t.Fatalf("Ping() with expired token error = %v", err)
	}
	if refreshCalls != 1 {
		t.Fatalf("refreshCalls = %d, want 1", refreshCalls)
	}
	loaded, err := onedrive.LoadToken(tokenPath)
	if err != nil {
		t.Fatalf("LoadToken() error = %v", err)
	}
	if loaded.AccessToken != refreshedAcc || loaded.RefreshToken != initRefresh {
		t.Fatalf("persisted refreshed token = %+v", loaded)
	}

	// Verify expired_token & access_denied fail cleanly without leaking device_code or secrets.
	for _, oauthErr := range []string{"expired_token", "access_denied"} {
		errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/devicecode") {
				writeGraphJSON(w, http.StatusOK, map[string]any{
					"device_code":      deviceCode,
					"user_code":        userCode,
					"verification_uri": verifyURI,
					"expires_in":       60,
					"interval":         1,
				})
				return
			}
			writeGraphJSON(w, http.StatusBadRequest, map[string]any{
				"error":             oauthErr,
				"error_description": "echoed " + deviceCode + " and " + initRefresh,
			})
		}))
		_, err := onedrive.LoginDeviceCode(ctx, onedrive.OAuthConfig{
			ClientID:      clientID,
			DeviceCodeURL: errSrv.URL + "/devicecode",
			TokenURL:      errSrv.URL + "/token",
			Sleep:         func(context.Context, time.Duration) error { return nil },
		}, nil)
		errSrv.Close()
		if err == nil {
			t.Fatalf("LoginDeviceCode(%s) expected error", oauthErr)
		}
		if strings.Contains(err.Error(), deviceCode) || strings.Contains(err.Error(), initRefresh) {
			t.Fatalf("LoginDeviceCode(%s) leaked secret in error: %v", oauthErr, err)
		}
	}

	// Verify RefreshToken error redaction & DefaultClientID fallback.
	origDefault := onedrive.DefaultClientID
	t.Cleanup(func() { onedrive.DefaultClientID = origDefault })
	onedrive.DefaultClientID = "default-ldflags-od-client"

	var (
		errSrvMu        sync.Mutex
		seenRefreshCIDs []string
	)
	refreshErrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		errSrvMu.Lock()
		seenRefreshCIDs = append(seenRefreshCIDs, r.Form.Get("client_id"))
		errSrvMu.Unlock()
		writeGraphJSON(w, http.StatusBadRequest, map[string]any{
			"error":             "invalid_grant",
			"error_description": "leaked " + initRefresh + " " + initAccess,
		})
	}))
	defer refreshErrSrv.Close()

	_, err = onedrive.RefreshToken(ctx, onedrive.OAuthConfig{
		AccountType: onedrive.AccountBusiness,
		TenantID:    "contoso.onmicrosoft.com",
		TokenURL:    refreshErrSrv.URL,
	}, initRefresh)
	if err == nil {
		t.Fatal("RefreshToken expected error")
	}
	if strings.Contains(err.Error(), initRefresh) {
		t.Fatalf("RefreshToken leaked refresh_token: %v", err)
	}
	errSrvMu.Lock()
	if len(seenRefreshCIDs) != 1 || seenRefreshCIDs[0] != "default-ldflags-od-client" {
		t.Fatalf("fallback client_ids = %v, want [default-ldflags-od-client]", seenRefreshCIDs)
	}
	errSrvMu.Unlock()

	// Verify default authority URLs & scopes for personal (consumers) and business (organizations / custom tenant).
	for _, tc := range []struct {
		name       string
		acct       string
		tenant     string
		wantDCURL  string
		wantTokURL string
		wantScope  string
	}{
		{
			name:       "personal_defaults",
			acct:       onedrive.AccountPersonal,
			wantDCURL:  "https://login.microsoftonline.com/consumers/oauth2/v2.0/devicecode",
			wantTokURL: "https://login.microsoftonline.com/consumers/oauth2/v2.0/token",
			wantScope:  "Files.ReadWrite.AppFolder offline_access",
		},
		{
			name:       "business_organizations_defaults",
			acct:       onedrive.AccountBusiness,
			wantDCURL:  "https://login.microsoftonline.com/organizations/oauth2/v2.0/devicecode",
			wantTokURL: "https://login.microsoftonline.com/organizations/oauth2/v2.0/token",
			wantScope:  "Files.ReadWrite offline_access",
		},
		{
			name:       "business_custom_tenant_defaults",
			acct:       onedrive.AccountBusiness,
			tenant:     "contoso.onmicrosoft.com",
			wantDCURL:  "https://login.microsoftonline.com/contoso.onmicrosoft.com/oauth2/v2.0/devicecode",
			wantTokURL: "https://login.microsoftonline.com/contoso.onmicrosoft.com/oauth2/v2.0/token",
			wantScope:  "Files.ReadWrite offline_access",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotDCURL, gotTokURL, gotReqScope string
			rtClient := &http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					bodyBytes, _ := io.ReadAll(r.Body)
					vals, _ := url.ParseQuery(string(bodyBytes))
					switch {
					case strings.HasSuffix(r.URL.Path, "/devicecode"):
						gotDCURL = r.URL.String()
						gotReqScope = vals.Get("scope")
						return jsonHTTPResp(http.StatusOK, map[string]any{
							"device_code":      "dc-1",
							"user_code":        "UC-1",
							"verification_uri": "https://microsoft.com/devicelogin",
							"expires_in":       60,
							"interval":         1,
						}), nil
					case strings.HasSuffix(r.URL.Path, "/token"):
						gotTokURL = r.URL.String()
						return jsonHTTPResp(http.StatusOK, map[string]any{
							"access_token":  "tok-1",
							"refresh_token": "ref-1",
							"expires_in":    3600,
						}), nil
					default:
						return jsonHTTPResp(http.StatusNotFound, map[string]any{"error": "not_found"}), nil
					}
				}),
			}
			tokOut, err := onedrive.LoginDeviceCode(ctx, onedrive.OAuthConfig{
				ClientID:    "cid-default-url",
				AccountType: tc.acct,
				TenantID:    tc.tenant,
				HTTPClient:  rtClient,
				Sleep:       func(context.Context, time.Duration) error { return nil },
			}, nil)
			if err != nil {
				t.Fatalf("LoginDeviceCode(%s) error = %v", tc.name, err)
			}
			if gotDCURL != tc.wantDCURL {
				t.Errorf("devicecode URL = %q, want %q", gotDCURL, tc.wantDCURL)
			}
			if gotTokURL != tc.wantTokURL {
				t.Errorf("token URL = %q, want %q", gotTokURL, tc.wantTokURL)
			}
			if gotReqScope != tc.wantScope || tokOut.Scope != tc.wantScope {
				t.Errorf("scope = (%q, %q), want %q", gotReqScope, tokOut.Scope, tc.wantScope)
			}
		})
	}

	// Also verify APIStore redacts both AccessToken and RefreshToken when token refresh fails.
	errTokFile := filepath.Join(t.TempDir(), "err-token.json")
	if err := onedrive.SaveToken(errTokFile, &onedrive.Token{
		AccessToken:  initAccess,
		RefreshToken: initRefresh,
		Expiry:       time.Now().Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	errStore, err := onedrive.NewAPIStore("od-err-redact", onedrive.APIConfig{
		OAuth: onedrive.OAuthConfig{
			ClientID:  clientID,
			TokenFile: errTokFile,
			TokenURL:  refreshErrSrv.URL,
		},
		BaseURL: graphSrv.baseURL(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := errStore.Ping(ctx); err == nil {
		t.Fatal("expected Ping error when refresh fails")
	} else if strings.Contains(err.Error(), initAccess) || strings.Contains(err.Error(), initRefresh) {
		t.Fatalf("APIStore leaked token during failed refresh: %v", err)
	}
}

func TestOneDriveAPIStoreContractAndChunkedUpload(t *testing.T) {
	for _, tc := range []struct {
		name        string
		accountType string
		prefix      string
		scopePrefix string
	}{
		{
			name:        "personal_approot",
			accountType: onedrive.AccountPersonal,
			scopePrefix: "approot",
		},
		{
			name:        "business_apps_bakguard",
			accountType: onedrive.AccountBusiness,
			prefix:      "workstation/prod",
			scopePrefix: "root/Apps/BakGuard/workstation/prod",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const tokVal = "od-contract-token"
			graphSrv := newMockGraphServer(t, tokVal)
			graphSrv.redirectGet = true // exercise 302 redirect handling on GET /content

			tokenFile := filepath.Join(t.TempDir(), "od-token.json")
			if err := onedrive.SaveToken(tokenFile, &onedrive.Token{
				AccessToken:  tokVal,
				RefreshToken: "od-contract-refresh",
				TokenType:    "Bearer",
				Expiry:       time.Now().Add(time.Hour),
			}); err != nil {
				t.Fatalf("SaveToken() error = %v", err)
			}

			st, err := onedrive.NewAPIStore("od-"+tc.name, onedrive.APIConfig{
				Prefix:      tc.prefix,
				AccountType: tc.accountType,
				OAuth: onedrive.OAuthConfig{
					ClientID:  "cid",
					TokenFile: tokenFile,
				},
				BaseURL: graphSrv.baseURL(),
			})
			if err != nil {
				t.Fatalf("NewAPIStore() error = %v", err)
			}
			if st.Type() != "onedrive" {
				t.Fatalf("Type() = %q, want onedrive", st.Type())
			}
			if _, ok := any(st).(store.AtomicLocker); ok {
				t.Fatal("APIStore must not implement store.AtomicLocker")
			}

			storetest.RunContract(t, st)

			// Verify object landed under expected personal approot or business /Apps/BakGuard path.
			ctx := context.Background()
			if err := st.Put(ctx, "verify/root-check.txt", bytes.NewReader([]byte("ok")), 2); err != nil {
				t.Fatalf("Put(verify) error = %v", err)
			}
			if !graphSrv.hasKey(tc.scopePrefix + "/verify/root-check.txt") {
				t.Fatalf("expected object under %q in mock Graph server", tc.scopePrefix+"/verify/root-check.txt")
			}
			if graphSrv.dlAuthSawHdr.Load() != 0 {
				t.Fatalf("Authorization header was leaked on redirected download %d times", graphSrv.dlAuthSawHdr.Load())
			}
		})
	}

	t.Run("ChunkedUploadSessionUnknownSizeAnd401Pagination", func(t *testing.T) {
		const (
			oldTok = "expired-graph-token"
			newTok = "fresh-graph-token"
		)
		oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeGraphJSON(w, http.StatusOK, map[string]any{
				"access_token": newTok,
				"token_type":   "Bearer",
				"expires_in":   3600,
			})
		}))
		defer oauthSrv.Close()

		graphSrv := newMockGraphServer(t, oldTok)
		graphSrv.listPageSize = 2

		tokenFile := filepath.Join(t.TempDir(), "token.json")
		if err := onedrive.SaveToken(tokenFile, &onedrive.Token{
			AccessToken:  oldTok,
			RefreshToken: "refresh-401",
			TokenType:    "Bearer",
			Expiry:       time.Now().Add(time.Hour),
		}); err != nil {
			t.Fatalf("SaveToken() error = %v", err)
		}

		st, err := onedrive.NewAPIStore("od-large", onedrive.APIConfig{
			AccountType: onedrive.AccountPersonal,
			OAuth: onedrive.OAuthConfig{
				ClientID:  "cid",
				TokenFile: tokenFile,
				TokenURL:  oauthSrv.URL,
			},
			BaseURL: graphSrv.baseURL(),
		})
		if err != nil {
			t.Fatalf("NewAPIStore() error = %v", err)
		}

		// Force 401 refresh on first Ping.
		graphSrv.setValidToken(newTok)
		ctx := context.Background()
		if err := st.Ping(ctx); err != nil {
			t.Fatalf("Ping() after 401 error = %v", err)
		}
		if graphSrv.auth401Count.Load() == 0 {
			t.Fatal("expected initial 401 response before retry")
		}

		// Large payload > 4 MiB (SimpleUploadThreshold) and > 3.2 MiB (ChunkSize) -> 3 chunks via createUploadSession.
		largeSize := (7 << 20) + 54321
		largePayload := bytes.Repeat([]byte("ODGRAPH8"), largeSize/8+1)[:largeSize]
		for i := range 256 {
			largePayload[i*1024] = byte(i)
		}
		largeKey := "blobs/sha256/01/02/large.bin"
		if err := st.Put(ctx, largeKey, bytes.NewReader(largePayload), int64(len(largePayload))); err != nil {
			t.Fatalf("Put(large) error = %v", err)
		}
		if graphSrv.sessionHits.Load() != 1 {
			t.Fatalf("sessionHits = %d, want 1", graphSrv.sessionHits.Load())
		}
		if graphSrv.simplePutHits.Load() != 0 {
			t.Fatalf("simplePutHits = %d, want 0 for large upload", graphSrv.simplePutHits.Load())
		}
		if graphSrv.chunkPutHits.Load() != 3 {
			t.Fatalf("chunkPutHits = %d, want 3 (3.2 MiB + 3.2 MiB + remainder)", graphSrv.chunkPutHits.Load())
		}
		if graphSrv.sasAuthSawHdr.Load() != 0 {
			t.Fatalf("Authorization header was leaked to uploadUrl %d times", graphSrv.sasAuthSawHdr.Load())
		}

		rc, err := st.Get(ctx, largeKey)
		if err != nil {
			t.Fatalf("Get(large) error = %v", err)
		}
		gotLarge, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil || !bytes.Equal(gotLarge, largePayload) {
			t.Fatalf("large download mismatch: len=%d want=%d err=%v", len(gotLarge), len(largePayload), err)
		}

		// Unknown-size stream (size < 0) > ChunkSize spools to 0600 temp file and uploads via createUploadSession.
		prevSessions := graphSrv.sessionHits.Load()
		unknownSize := (4 << 20) + 111
		unknownPayload := bytes.Repeat([]byte("STREAMOD"), unknownSize/8+1)[:unknownSize]
		if err := st.Put(ctx, "streams/unknown.bin", bytes.NewReader(unknownPayload), -1); err != nil {
			t.Fatalf("Put(unknown size) error = %v", err)
		}
		if graphSrv.sessionHits.Load() != prevSessions+1 {
			t.Fatalf("unknown-size Put must use createUploadSession; sessionHits=%d want=%d", graphSrv.sessionHits.Load(), prevSessions+1)
		}
		rc2, err := st.Get(ctx, "streams/unknown.bin")
		if err != nil {
			t.Fatalf("Get(unknown) error = %v", err)
		}
		gotUnknown, err := io.ReadAll(rc2)
		_ = rc2.Close()
		if err != nil || !bytes.Equal(gotUnknown, unknownPayload) {
			t.Fatalf("unknown-size mismatch: len=%d want=%d err=%v", len(gotUnknown), len(unknownPayload), err)
		}

		// Unknown-size empty stream (size == -1, 0 bytes) falls back safely to simple PUT.
		if err := st.Put(ctx, "streams/empty.bin", bytes.NewReader(nil), -1); err != nil {
			t.Fatalf("Put(empty unknown size) error = %v", err)
		}
		infoEmpty, err := st.Stat(ctx, "streams/empty.bin")
		if err != nil || infoEmpty.Size != 0 {
			t.Fatalf("Stat(empty unknown) = %+v, err=%v", infoEmpty, err)
		}

		// Unknown-size small stream (size == -1, 128 bytes) also works via createUploadSession.
		smallUnknown := bytes.Repeat([]byte("SM"), 64)
		if err := st.Put(ctx, "streams/small-unknown.bin", bytes.NewReader(smallUnknown), -1); err != nil {
			t.Fatalf("Put(small unknown) error = %v", err)
		}
		rcSmall, err := st.Get(ctx, "streams/small-unknown.bin")
		if err != nil {
			t.Fatalf("Get(small unknown) error = %v", err)
		}
		gotSmall, err := io.ReadAll(rcSmall)
		_ = rcSmall.Close()
		if err != nil || !bytes.Equal(gotSmall, smallUnknown) {
			t.Fatalf("small unknown mismatch: len=%d err=%v", len(gotSmall), err)
		}

		// Exact SimpleUploadThreshold (4 MiB) uses simple PUT; +1 byte uses upload session.
		baseSimple := graphSrv.simplePutHits.Load()
		baseSess := graphSrv.sessionHits.Load()
		exact4M := bytes.Repeat([]byte("4"), 4<<20)
		if err := st.Put(ctx, "thresholds/exact-4m.bin", bytes.NewReader(exact4M), int64(len(exact4M))); err != nil {
			t.Fatalf("Put(4MiB) error = %v", err)
		}
		if graphSrv.simplePutHits.Load() != baseSimple+1 || graphSrv.sessionHits.Load() != baseSess {
			t.Fatalf("4 MiB exact should use simple PUT: simple=%d->%d sess=%d->%d", baseSimple, graphSrv.simplePutHits.Load(), baseSess, graphSrv.sessionHits.Load())
		}
		over4M := make([]byte, (4<<20)+1)
		over4M[len(over4M)-1] = 'X'
		if err := st.Put(ctx, "thresholds/over-4m.bin", bytes.NewReader(over4M), int64(len(over4M))); err != nil {
			t.Fatalf("Put(4MiB+1) error = %v", err)
		}
		if graphSrv.sessionHits.Load() != baseSess+1 {
			t.Fatalf("4 MiB + 1 should use upload session: sess=%d->%d", baseSess, graphSrv.sessionHits.Load())
		}

		// Paginated List with special characters (spaces, #, ?, %, :, ') and non-trailing-slash prefix.
		specialKey := "dir space/file #1?%20:colon'q.txt"
		if err := st.Put(ctx, specialKey, bytes.NewReader([]byte("special-ok")), 10); err != nil {
			t.Fatalf("Put(specialKey) error = %v", err)
		}
		if infoSpec, err := st.Stat(ctx, specialKey); err != nil || infoSpec.Size != 10 {
			t.Fatalf("Stat(specialKey) = %+v, err = %v", infoSpec, err)
		}
		rcSpec, err := st.Get(ctx, specialKey)
		if err != nil {
			t.Fatalf("Get(specialKey) error = %v", err)
		}
		gotSpec, _ := io.ReadAll(rcSpec)
		_ = rcSpec.Close()
		if string(gotSpec) != "special-ok" {
			t.Fatalf("Get(specialKey) = %q, want special-ok", gotSpec)
		}
		if listedSpec, err := st.List(ctx, "dir space/"); err != nil || len(listedSpec) != 1 || listedSpec[0].Key != specialKey {
			t.Fatalf("List(dir space/) = %+v, err = %v", listedSpec, err)
		}
		if err := st.Delete(ctx, specialKey); err != nil {
			t.Fatalf("Delete(specialKey) error = %v", err)
		}

		for _, k := range []string{"dir'1/file #1?.txt", "dir'10/other.txt", "dir'1/sub/nested.txt"} {
			if err := st.Put(ctx, k, bytes.NewReader([]byte(k)), int64(len(k))); err != nil {
				t.Fatalf("Put(%q) error = %v", k, err)
			}
		}
		listedNoSlash, err := st.List(ctx, "dir'1")
		if err != nil {
			t.Fatalf("List(no slash) error = %v", err)
		}
		if len(listedNoSlash) != 3 {
			t.Fatalf("List(dir'1) len = %d, want 3: %+v", len(listedNoSlash), listedNoSlash)
		}
		listedSlash, err := st.List(ctx, "dir'1/")
		if err != nil {
			t.Fatalf("List(slash) error = %v", err)
		}
		if len(listedSlash) != 2 {
			t.Fatalf("List(dir'1/) len = %d, want 2: %+v", len(listedSlash), listedSlash)
		}

		// Stat on a folder must return store.ErrNotFound.
		if _, err := st.Stat(ctx, "dir'1"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("Stat(folder) error = %v, want ErrNotFound", err)
		}

		// Validation errors in NewAPIStore.
		if _, err := onedrive.NewAPIStore("bad-chunk", onedrive.APIConfig{ChunkSize: 1024}); err == nil {
			t.Fatal("NewAPIStore with non-320KiB-multiple ChunkSize must fail")
		}
		if _, err := onedrive.NewAPIStore("bad-acct", onedrive.APIConfig{AccountType: "enterprise"}); err == nil {
			t.Fatal("NewAPIStore with invalid AccountType must fail")
		}
	})
}

func TestOneDriveTransportErrorRedactsPreAuthURLs(t *testing.T) {
	const (
		tokVal        = "valid-od-token"
		sasSecret     = "super-secret-sas-token"
		sasSig        = "super-secret-sas-sig"
		dlTokenSecret = "super-secret-dl-tempauth"
		dlSigSecret   = "super-secret-dl-sig"
	)

	tokenFile := filepath.Join(t.TempDir(), "token.json")
	if err := onedrive.SaveToken(tokenFile, &onedrive.Token{
		AccessToken:  tokVal,
		RefreshToken: "rt",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	t.Run("sendSessionChunk_transport_error", func(t *testing.T) {
		uploadURL := "https://upload.example.invalid/sessions/abc?tempauth=" + sasSecret + "&sig=" + sasSig
		client := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/createUploadSession") {
					return jsonHTTPResp(http.StatusOK, map[string]any{
						"uploadUrl": uploadURL,
					}), nil
				}
				if r.URL.Host == "upload.example.invalid" {
					// Return transport error (wrapped by http.Client.Do in *url.Error)
					// plus echo the full uploadURL inside the underlying error to verify full redaction.
					return nil, fmt.Errorf("tls handshake EOF talking to %s", uploadURL)
				}
				return jsonHTTPResp(http.StatusNotFound, map[string]any{"error": "unexpected"}), nil
			}),
		}

		st, err := onedrive.NewAPIStore("od-sas-err", onedrive.APIConfig{
			OAuth: onedrive.OAuthConfig{
				ClientID:  "cid",
				TokenFile: tokenFile,
			},
			BaseURL:               "https://graph.example.invalid/v1.0",
			SimpleUploadThreshold: 1024,
			ChunkSize:             onedrive.UploadChunkUnit,
			HTTPClient:            client,
		})
		if err != nil {
			t.Fatal(err)
		}

		payload := bytes.Repeat([]byte("A"), 2048)
		err = st.Put(context.Background(), "blobs/sas-fail.bin", bytes.NewReader(payload), int64(len(payload)))
		if err == nil {
			t.Fatal("expected Put error on upload session transport failure")
		}
		for _, leak := range []string{sasSecret, sasSig, "tempauth=", "sig="} {
			if strings.Contains(err.Error(), leak) {
				t.Fatalf("Put error leaked %q: %v", leak, err)
			}
		}
	})

	t.Run("redirected_get_transport_error", func(t *testing.T) {
		dlURL := "https://preauth.example.invalid/content/123?tempauth=" + dlTokenSecret + "&sig=" + dlSigSecret
		client := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, ":/content") {
					return &http.Response{
						StatusCode: http.StatusFound,
						Header:     http.Header{"Location": []string{dlURL}},
						Body:       http.NoBody,
						Request:    r,
					}, nil
				}
				if r.URL.Host == "preauth.example.invalid" {
					return nil, errors.New("connection reset by peer")
				}
				return jsonHTTPResp(http.StatusNotFound, map[string]any{"error": "unexpected"}), nil
			}),
		}

		st, err := onedrive.NewAPIStore("od-dl-err", onedrive.APIConfig{
			OAuth: onedrive.OAuthConfig{
				ClientID:  "cid",
				TokenFile: tokenFile,
			},
			BaseURL:    "https://graph.example.invalid/v1.0",
			HTTPClient: client,
		})
		if err != nil {
			t.Fatal(err)
		}

		rc, err := st.Get(context.Background(), "blobs/dl-fail.bin")
		if err == nil {
			_ = rc.Close()
			t.Fatal("expected Get error on redirected download transport failure")
		}
		for _, leak := range []string{dlTokenSecret, dlSigSecret, "tempauth=", "sig="} {
			if strings.Contains(err.Error(), leak) {
				t.Fatalf("Get error leaked %q: %v", leak, err)
			}
		}
	})
}

func TestOneDriveInvalidNextExpectedRanges(t *testing.T) {
	const tokVal = "valid-od-token"
	tokenFile := filepath.Join(t.TempDir(), "token.json")
	if err := onedrive.SaveToken(tokenFile, &onedrive.Token{
		AccessToken:  tokVal,
		RefreshToken: "rt",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name               string
		nextExpectedRanges []string
	}{
		{
			name:               "zero_progress",
			nextExpectedRanges: []string{"0-399999"},
		},
		{
			name:               "out_of_range",
			nextExpectedRanges: []string{"350000-399999"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var chunkCalls atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, ":/createUploadSession") && r.Method == http.MethodPost:
					writeGraphJSON(w, http.StatusOK, map[string]any{
						"uploadUrl": "http://" + r.Host + "/upload-session/sess-bad-range",
					})
				case r.URL.Path == "/upload-session/sess-bad-range" && r.Method == http.MethodPut:
					n := chunkCalls.Add(1)
					if n == 1 {
						writeGraphJSON(w, http.StatusAccepted, map[string]any{
							"nextExpectedRanges": tc.nextExpectedRanges,
						})
						return
					}
					// If client wrongly ignored the invalid range and sent chunk 2, fail explicitly.
					writeGraphJSON(w, http.StatusCreated, map[string]any{"id": "should-not-complete"})
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			st, err := onedrive.NewAPIStore("od-range-"+tc.name, onedrive.APIConfig{
				OAuth: onedrive.OAuthConfig{
					ClientID:  "cid",
					TokenFile: tokenFile,
				},
				BaseURL:               srv.URL + "/v1.0",
				SimpleUploadThreshold: 1024,
				ChunkSize:             onedrive.UploadChunkUnit, // 327680 bytes
			})
			if err != nil {
				t.Fatal(err)
			}

			payload := bytes.Repeat([]byte("R"), 400000) // > 327680 so chunk 1 expects 202
			err = st.Put(context.Background(), "blobs/"+tc.name+".bin", bytes.NewReader(payload), int64(len(payload)))
			if err == nil {
				t.Fatalf("Put(%s) unexpectedly succeeded despite invalid nextExpectedRanges %v (chunkCalls=%d)", tc.name, tc.nextExpectedRanges, chunkCalls.Load())
			}
			if chunkCalls.Load() != 1 {
				t.Fatalf("Put(%s) chunkCalls = %d, want 1 (must abort immediately on invalid nextExpectedRanges)", tc.name, chunkCalls.Load())
			}
		})
	}
}

func TestOneDriveExplicitNullFacets(t *testing.T) {
	const tokVal = "valid-od-token"
	tokenFile := filepath.Join(t.TempDir(), "token.json")
	if err := onedrive.SaveToken(tokenFile, &onedrive.Token{
		AccessToken:  tokVal,
		RefreshToken: "rt",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.EscapedPath()
		switch {
		case p == "/v1.0/me/drive/special/approot:/docs/report.txt:":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"id": "file-1",
				"name": "report.txt",
				"size": 42,
				"lastModifiedDateTime": "2026-12-16T00:00:00Z",
				"eTag": "\"etag-1\"",
				"file": {},
				"folder": null
			}`)
		case p == "/v1.0/me/drive/special/approot:/docs/nofile.txt:":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"id": "file-2",
				"name": "nofile.txt",
				"size": 7,
				"lastModifiedDateTime": "2026-12-16T00:00:00Z",
				"folder": null
			}`)
		case p == "/v1.0/me/drive/special/approot/children":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"value": [
					{
						"id": "file-top",
						"name": "top.txt",
						"size": 12,
						"lastModifiedDateTime": "2026-12-16T00:00:00Z",
						"eTag": "\"etag-top\"",
						"file": {},
						"folder": null
					},
					{
						"id": "dir-docs",
						"name": "docs",
						"lastModifiedDateTime": "2026-12-16T00:00:00Z",
						"file": null,
						"folder": {"childCount": 1}
					}
				]
			}`)
		case p == "/v1.0/me/drive/special/approot:/docs:/children":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"value": [
					{
						"id": "file-1",
						"name": "report.txt",
						"size": 42,
						"lastModifiedDateTime": "2026-12-16T00:00:00Z",
						"eTag": "\"etag-1\"",
						"file": {},
						"folder": null
					}
				]
			}`)
		default:
			writeGraphJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": "itemNotFound"}})
		}
	}))
	defer srv.Close()

	st, err := onedrive.NewAPIStore("od-null-facets", onedrive.APIConfig{
		OAuth: onedrive.OAuthConfig{
			ClientID:  "cid",
			TokenFile: tokenFile,
		},
		BaseURL: srv.URL + "/v1.0",
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	info, err := st.Stat(ctx, "docs/report.txt")
	if err != nil {
		t.Fatalf("Stat(file with folder:null) error = %v", err)
	}
	if info.Key != "docs/report.txt" || info.Size != 42 {
		t.Fatalf("Stat() = %+v, want docs/report.txt size=42", info)
	}
	infoNoFile, err := st.Stat(ctx, "docs/nofile.txt")
	if err != nil {
		t.Fatalf("Stat(file with folder:null and omitted file) error = %v", err)
	}
	if infoNoFile.Key != "docs/nofile.txt" || infoNoFile.Size != 7 {
		t.Fatalf("Stat(nofile.txt) = %+v, want size=7", infoNoFile)
	}

	objs, err := st.List(ctx, "")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	var keys []string
	for _, o := range objs {
		keys = append(keys, o.Key)
	}
	wantKeys := []string{"docs/report.txt", "top.txt"}
	if !slices.Equal(keys, wantKeys) {
		t.Fatalf("List() keys = %v, want %v", keys, wantKeys)
	}
}

func TestOneDriveNextLinkOriginValidation(t *testing.T) {
	const tokVal = "secret-bearer-token"
	tokenFile := filepath.Join(t.TempDir(), "token.json")
	if err := onedrive.SaveToken(tokenFile, &onedrive.Token{
		AccessToken:  tokVal,
		RefreshToken: "rt",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	t.Run("rejects_different_host_without_sending_token", func(t *testing.T) {
		var evilHits atomic.Int64
		var evilSawAuth atomic.Int64
		evilSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			evilHits.Add(1)
			if r.Header.Get("Authorization") != "" {
				evilSawAuth.Add(1)
			}
			writeGraphJSON(w, http.StatusOK, map[string]any{"value": []any{}})
		}))
		defer evilSrv.Close()

		goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeGraphJSON(w, http.StatusOK, map[string]any{
				"value": []any{
					map[string]any{
						"id":                   "1",
						"name":                 "a.txt",
						"size":                 1,
						"lastModifiedDateTime": "2026-12-16T00:00:00Z",
						"file":                 map[string]any{},
					},
				},
				"@odata.nextLink": evilSrv.URL + "/steal?$skiptoken=2",
			})
		}))
		defer goodSrv.Close()

		st, err := onedrive.NewAPIStore("od-evil-nextlink", onedrive.APIConfig{
			OAuth: onedrive.OAuthConfig{
				ClientID:  "cid",
				TokenFile: tokenFile,
			},
			BaseURL: goodSrv.URL + "/v1.0",
		})
		if err != nil {
			t.Fatal(err)
		}

		if _, err := st.List(context.Background(), ""); err == nil {
			t.Fatal("List() with cross-origin @odata.nextLink succeeded, want error")
		}
		if evilHits.Load() != 0 || evilSawAuth.Load() != 0 {
			t.Fatalf("cross-origin @odata.nextLink was contacted (hits=%d, auth=%d)", evilHits.Load(), evilSawAuth.Load())
		}
	})

	for _, tc := range []struct {
		name     string
		nextLink string
	}{
		{
			name:     "rejects_https_to_http_downgrade",
			nextLink: "http://graph.example.invalid/v1.0/me/drive/special/approot/children?$skiptoken=2",
		},
		{
			name:     "rejects_protocol_relative_host_change",
			nextLink: "//evil.example.invalid/v1.0/me/drive/special/approot/children?$skiptoken=2",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int64
			client := &http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					n := calls.Add(1)
					if n == 1 {
						return jsonHTTPResp(http.StatusOK, map[string]any{
							"value":           []any{},
							"@odata.nextLink": tc.nextLink,
						}), nil
					}
					return jsonHTTPResp(http.StatusOK, map[string]any{"value": []any{}}), nil
				}),
			}
			st, err := onedrive.NewAPIStore("od-nextlink-"+tc.name, onedrive.APIConfig{
				OAuth: onedrive.OAuthConfig{
					ClientID:  "cid",
					TokenFile: tokenFile,
				},
				BaseURL:    "https://graph.example.invalid/v1.0",
				HTTPClient: client,
			})
			if err != nil {
				t.Fatal(err)
			}

			if _, err := st.List(context.Background(), ""); err == nil {
				t.Fatalf("List() with %s unexpectedly succeeded", tc.name)
			}
			if calls.Load() != 1 {
				t.Fatalf("calls = %d, want 1 (must reject invalid @odata.nextLink before requesting it)", calls.Load())
			}
		})
	}
}
