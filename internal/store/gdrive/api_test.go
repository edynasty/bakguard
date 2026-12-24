package gdrive_test

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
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
	"github.com/edynasty/bakguard/internal/store/gdrive"
	"github.com/edynasty/bakguard/internal/store/storetest"
)

const driveFolderMime = "application/vnd.google-apps.folder"

type mockDriveItem struct {
	ID           string
	Name         string
	Parents      []string
	MimeType     string
	Space        string
	Data         []byte
	ModifiedTime time.Time
	Trashed      bool
}

type mockUploadSession struct {
	FileID   string
	Name     string
	Parents  []string
	Space    string
	IsUpdate bool
	Buf      bytes.Buffer
	Expected int64 // -1 if unknown until final Content-Range
}

type mockDriveServer struct {
	t *testing.T

	mu            sync.Mutex
	nextID        int
	nextUpload    int
	items         map[string]*mockDriveItem
	uploads       map[string]*mockUploadSession
	validTokens   map[string]bool
	listPageSize  int
	multipartHits atomic.Int64
	resumableHits atomic.Int64
	chunkPuts     atomic.Int64
	status308Hits atomic.Int64
	auth401Count  atomic.Int64

	srv *httptest.Server
}

func newMockDriveServer(t *testing.T, initialToken string) *mockDriveServer {
	t.Helper()
	m := &mockDriveServer{
		t:           t,
		items:       make(map[string]*mockDriveItem),
		uploads:     make(map[string]*mockUploadSession),
		validTokens: map[string]bool{initialToken: true},
	}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockDriveServer) setValidToken(tok string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.validTokens = map[string]bool{tok: true}
}

func (m *mockDriveServer) revokeAllTokens() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.validTokens = make(map[string]bool)
}

func (m *mockDriveServer) baseURL() string {
	return m.srv.URL + "/drive/v3"
}

func (m *mockDriveServer) uploadURL() string {
	return m.srv.URL + "/upload/drive/v3"
}

func (m *mockDriveServer) countFoldersNamed(name, parentID, space string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, it := range m.items {
		if it.Trashed || it.MimeType != driveFolderMime || it.Space != space || it.Name != name {
			continue
		}
		if slices.Contains(it.Parents, parentID) {
			count++
		}
	}
	return count
}

func (m *mockDriveServer) deleteFoldersNamed(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, it := range m.items {
		if it.MimeType == driveFolderMime && it.Name == name {
			delete(m.items, id)
		}
	}
}

func (m *mockDriveServer) checkAuth(r *http.Request) bool {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return false
	}
	tok := strings.TrimPrefix(auth, "Bearer ")
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.validTokens[tok]
}

func (m *mockDriveServer) handle(w http.ResponseWriter, r *http.Request) {
	if !m.checkAuth(r) {
		m.auth401Count.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":401,"message":"Invalid Credentials"}}`))
		return
	}

	switch {
	case r.URL.Path == "/drive/v3/files" && r.Method == http.MethodGet:
		m.handleList(w, r)
	case r.URL.Path == "/drive/v3/files" && r.Method == http.MethodPost:
		m.handleCreateMetadataOnly(w, r)
	case strings.HasPrefix(r.URL.Path, "/drive/v3/files/"):
		id := strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")
		switch r.Method {
		case http.MethodGet:
			m.handleGetFile(w, r, id)
		case http.MethodDelete:
			m.handleDeleteFile(w, r, id)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	case r.URL.Path == "/upload/drive/v3/files" && (r.Method == http.MethodPost || r.Method == http.MethodPut):
		m.handleUpload(w, r, "")
	case strings.HasPrefix(r.URL.Path, "/upload/drive/v3/files/") && (r.Method == http.MethodPatch || r.Method == http.MethodPut):
		id := strings.TrimPrefix(r.URL.Path, "/upload/drive/v3/files/")
		m.handleUpload(w, r, id)
	case strings.HasPrefix(r.URL.Path, "/upload/session/") && r.Method == http.MethodPut:
		sessID := strings.TrimPrefix(r.URL.Path, "/upload/session/")
		m.handleResumableChunk(w, r, sessID)
	default:
		http.Error(w, "not found: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
	}
}

func (m *mockDriveServer) handleList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	space := q.Get("spaces")
	if space == "" {
		space = "drive"
	}
	queryExpr := q.Get("q")
	pageToken := q.Get("pageToken")
	pageSize := 1000
	if ps := q.Get("pageSize"); ps != "" {
		if parsed, err := strconv.Atoi(ps); err == nil && parsed > 0 {
			pageSize = parsed
		}
	}
	if m.listPageSize > 0 && m.listPageSize < pageSize && queryExpr != "" && !strings.Contains(queryExpr, "name = ") {
		pageSize = m.listPageSize
	}

	pred, err := parseDriveQuery(queryExpr)
	if err != nil {
		http.Error(w, "invalid query: "+err.Error(), http.StatusBadRequest)
		return
	}

	m.mu.Lock()
	var matched []*mockDriveItem
	for _, it := range m.items {
		if it.Space != space {
			continue
		}
		if pred(it) {
			matched = append(matched, it)
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		return matched[i].ID < matched[j].ID
	})

	start := 0
	if pageToken != "" {
		if parsed, err := strconv.Atoi(pageToken); err == nil && parsed >= 0 {
			start = parsed
		}
	}
	if start > len(matched) {
		start = len(matched)
	}
	end := start + pageSize
	nextToken := ""
	if end < len(matched) {
		nextToken = strconv.Itoa(end)
	} else {
		end = len(matched)
	}

	files := make([]map[string]any, 0, end-start)
	for _, it := range matched[start:end] {
		files = append(files, itemToJSON(it))
	}
	m.mu.Unlock()

	writeJSONResp(w, http.StatusOK, map[string]any{
		"files":         files,
		"nextPageToken": nextToken,
	})
}

func (m *mockDriveServer) handleCreateMetadataOnly(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     string   `json:"name"`
		Parents  []string `json:"parents"`
		MimeType string   `json:"mimeType"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range body.Parents {
		if p != "root" && p != "appDataFolder" {
			if _, ok := m.items[p]; !ok {
				writeJSONResp(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": 404, "message": "parent not found"}})
				return
			}
		}
	}
	space := m.spaceFromParentsLocked(body.Parents)
	m.nextID++
	id := fmt.Sprintf("item-%06d", m.nextID)
	it := &mockDriveItem{
		ID:           id,
		Name:         body.Name,
		Parents:      slices.Clone(body.Parents),
		MimeType:     body.MimeType,
		Space:        space,
		ModifiedTime: time.Now().UTC(),
	}
	if it.MimeType == "" {
		it.MimeType = "application/octet-stream"
	}
	m.items[id] = it
	writeJSONResp(w, http.StatusOK, itemToJSON(it))
}

func (m *mockDriveServer) handleGetFile(w http.ResponseWriter, r *http.Request, id string) {
	m.mu.Lock()
	it, ok := m.items[id]
	if !ok || it.Trashed {
		m.mu.Unlock()
		writeJSONResp(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": 404, "message": "not found"}})
		return
	}
	data := slices.Clone(it.Data)
	jsonObj := itemToJSON(it)
	m.mu.Unlock()

	if r.URL.Query().Get("alt") == "media" {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}
	writeJSONResp(w, http.StatusOK, jsonObj)
}

func (m *mockDriveServer) handleDeleteFile(w http.ResponseWriter, _ *http.Request, id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.items[id]
	if !ok || it.Trashed {
		writeJSONResp(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": 404, "message": "not found"}})
		return
	}
	delete(m.items, id)
	w.WriteHeader(http.StatusNoContent)
}

func (m *mockDriveServer) handleUpload(w http.ResponseWriter, r *http.Request, existingID string) {
	uploadType := r.URL.Query().Get("uploadType")
	switch uploadType {
	case "multipart":
		m.multipartHits.Add(1)
		m.handleMultipartUpload(w, r, existingID)
	case "resumable":
		m.resumableHits.Add(1)
		m.handleResumableInit(w, r, existingID)
	default:
		http.Error(w, "unsupported uploadType: "+uploadType, http.StatusBadRequest)
	}
}

func (m *mockDriveServer) handleMultipartUpload(w http.ResponseWriter, r *http.Request, existingID string) {
	ct := r.Header.Get("Content-Type")
	mediaType, params, err := mime.ParseMediaType(ct)
	if err != nil || mediaType != "multipart/related" || params["boundary"] == "" {
		http.Error(w, "invalid multipart/related Content-Type: "+ct, http.StatusBadRequest)
		return
	}

	mr := multipart.NewReader(r.Body, params["boundary"])
	metaPart, err := mr.NextPart()
	if err != nil {
		http.Error(w, "missing metadata part: "+err.Error(), http.StatusBadRequest)
		return
	}
	var meta struct {
		Name     string   `json:"name"`
		Parents  []string `json:"parents"`
		MimeType string   `json:"mimeType"`
	}
	if err := json.NewDecoder(metaPart).Decode(&meta); err != nil {
		http.Error(w, "decode metadata part: "+err.Error(), http.StatusBadRequest)
		return
	}
	_ = metaPart.Close()

	dataPart, err := mr.NextPart()
	if err != nil {
		http.Error(w, "missing data part: "+err.Error(), http.StatusBadRequest)
		return
	}
	payload, err := io.ReadAll(dataPart)
	_ = dataPart.Close()
	if err != nil {
		http.Error(w, "read data part: "+err.Error(), http.StatusBadRequest)
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	var it *mockDriveItem
	if existingID != "" {
		var ok bool
		it, ok = m.items[existingID]
		if !ok || it.Trashed {
			writeJSONResp(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": 404, "message": "not found"}})
			return
		}
		if len(meta.Parents) > 0 {
			http.Error(w, "PATCH must not include parents in body", http.StatusBadRequest)
			return
		}
		it.Data = payload
		it.ModifiedTime = time.Now().UTC()
		if meta.Name != "" {
			it.Name = meta.Name
		}
	} else {
		for _, p := range meta.Parents {
			if p != "root" && p != "appDataFolder" {
				if _, ok := m.items[p]; !ok {
					writeJSONResp(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": 404, "message": "parent not found"}})
					return
				}
			}
		}
		m.nextID++
		id := fmt.Sprintf("item-%06d", m.nextID)
		it = &mockDriveItem{
			ID:           id,
			Name:         meta.Name,
			Parents:      slices.Clone(meta.Parents),
			MimeType:     "application/octet-stream",
			Space:        m.spaceFromParentsLocked(meta.Parents),
			Data:         payload,
			ModifiedTime: time.Now().UTC(),
		}
		m.items[id] = it
	}
	writeJSONResp(w, http.StatusOK, itemToJSON(it))
}

func (m *mockDriveServer) handleResumableInit(w http.ResponseWriter, r *http.Request, existingID string) {
	var meta struct {
		Name    string   `json:"name"`
		Parents []string `json:"parents"`
	}
	if err := json.NewDecoder(r.Body).Decode(&meta); err != nil {
		http.Error(w, "decode resumable metadata: "+err.Error(), http.StatusBadRequest)
		return
	}

	expected := int64(-1)
	if cl := r.Header.Get("X-Upload-Content-Length"); cl != "" {
		parsed, err := strconv.ParseInt(cl, 10, 64)
		if err != nil {
			http.Error(w, "invalid X-Upload-Content-Length", http.StatusBadRequest)
			return
		}
		expected = parsed
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	space := ""
	if existingID != "" {
		it, ok := m.items[existingID]
		if !ok || it.Trashed {
			writeJSONResp(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": 404, "message": "not found"}})
			return
		}
		if len(meta.Parents) > 0 {
			http.Error(w, "PATCH must not include parents", http.StatusBadRequest)
			return
		}
		space = it.Space
	} else {
		for _, p := range meta.Parents {
			if p != "root" && p != "appDataFolder" {
				if _, ok := m.items[p]; !ok {
					writeJSONResp(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": 404, "message": "parent not found"}})
					return
				}
			}
		}
		space = m.spaceFromParentsLocked(meta.Parents)
	}

	m.nextUpload++
	sessID := fmt.Sprintf("sess-%06d", m.nextUpload)
	m.uploads[sessID] = &mockUploadSession{
		FileID:   existingID,
		Name:     meta.Name,
		Parents:  slices.Clone(meta.Parents),
		Space:    space,
		IsUpdate: existingID != "",
		Expected: expected,
	}
	w.Header().Set("Location", m.srv.URL+"/upload/session/"+sessID)
	w.WriteHeader(http.StatusOK)
}

func (m *mockDriveServer) handleResumableChunk(w http.ResponseWriter, r *http.Request, sessID string) {
	m.chunkPuts.Add(1)
	chunk, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	cr := r.Header.Get("Content-Range")
	start, end, total, isZeroFinal, err := parseContentRange(cr)
	if err != nil {
		http.Error(w, "invalid Content-Range "+cr+": "+err.Error(), http.StatusBadRequest)
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.uploads[sessID]
	if !ok {
		http.Error(w, "upload session not found", http.StatusNotFound)
		return
	}

	if isZeroFinal {
		if total != 0 || len(chunk) != 0 || sess.Buf.Len() != 0 {
			http.Error(w, "invalid zero-byte final Content-Range", http.StatusBadRequest)
			return
		}
		it := m.commitUploadLocked(sessID, sess)
		writeJSONResp(w, http.StatusOK, itemToJSON(it))
		return
	}

	if start != int64(sess.Buf.Len()) {
		http.Error(w, fmt.Sprintf("unexpected chunk start %d (have %d)", start, sess.Buf.Len()), http.StatusRequestedRangeNotSatisfiable)
		return
	}
	if end-start+1 != int64(len(chunk)) {
		http.Error(w, fmt.Sprintf("chunk length %d does not match range %d-%d", len(chunk), start, end), http.StatusBadRequest)
		return
	}
	sess.Buf.Write(chunk)

	if total >= 0 && int64(sess.Buf.Len()) == total {
		it := m.commitUploadLocked(sessID, sess)
		writeJSONResp(w, http.StatusOK, itemToJSON(it))
		return
	}

	m.status308Hits.Add(1)
	w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", sess.Buf.Len()-1))
	w.WriteHeader(http.StatusPermanentRedirect)
}

func (m *mockDriveServer) commitUploadLocked(sessID string, sess *mockUploadSession) *mockDriveItem {
	delete(m.uploads, sessID)
	payload := slices.Clone(sess.Buf.Bytes())
	if sess.IsUpdate {
		it := m.items[sess.FileID]
		it.Data = payload
		it.ModifiedTime = time.Now().UTC()
		if sess.Name != "" {
			it.Name = sess.Name
		}
		return it
	}
	m.nextID++
	id := fmt.Sprintf("item-%06d", m.nextID)
	it := &mockDriveItem{
		ID:           id,
		Name:         sess.Name,
		Parents:      slices.Clone(sess.Parents),
		MimeType:     "application/octet-stream",
		Space:        sess.Space,
		Data:         payload,
		ModifiedTime: time.Now().UTC(),
	}
	m.items[id] = it
	return it
}

func (m *mockDriveServer) spaceFromParentsLocked(parents []string) string {
	for _, p := range parents {
		if p == "appDataFolder" {
			return "appDataFolder"
		}
		if it, ok := m.items[p]; ok {
			return it.Space
		}
	}
	return "drive"
}

func itemToJSON(it *mockDriveItem) map[string]any {
	sum := md5.Sum(it.Data)
	return map[string]any{
		"id":           it.ID,
		"name":         it.Name,
		"size":         strconv.Itoa(len(it.Data)),
		"modifiedTime": it.ModifiedTime.UTC().Format(time.RFC3339Nano),
		"md5Checksum":  hex.EncodeToString(sum[:]),
		"mimeType":     it.MimeType,
	}
}

func writeJSONResp(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func parseContentRange(cr string) (start, end, total int64, isZeroFinal bool, err error) {
	if cr == "bytes */0" {
		return 0, 0, 0, true, nil
	}
	if !strings.HasPrefix(cr, "bytes ") {
		return 0, 0, 0, false, fmt.Errorf("missing bytes prefix")
	}
	rest := strings.TrimPrefix(cr, "bytes ")
	rangePart, totalPart, ok := strings.Cut(rest, "/")
	if !ok {
		return 0, 0, 0, false, fmt.Errorf("missing slash")
	}
	startStr, endStr, ok := strings.Cut(rangePart, "-")
	if !ok {
		return 0, 0, 0, false, fmt.Errorf("missing dash")
	}
	start, err = strconv.ParseInt(startStr, 10, 64)
	if err != nil {
		return 0, 0, 0, false, err
	}
	end, err = strconv.ParseInt(endStr, 10, 64)
	if err != nil {
		return 0, 0, 0, false, err
	}
	if totalPart == "*" {
		total = -1
	} else {
		total, err = strconv.ParseInt(totalPart, 10, 64)
		if err != nil {
			return 0, 0, 0, false, err
		}
	}
	return start, end, total, false, nil
}

func parseDriveQuery(q string) (func(*mockDriveItem) bool, error) {
	if strings.TrimSpace(q) == "" {
		return func(*mockDriveItem) bool { return true }, nil
	}
	parts, err := splitTopLevelAnd(q)
	if err != nil {
		return nil, err
	}
	var checks []func(*mockDriveItem) bool
	for _, part := range parts {
		clause := strings.TrimSpace(part)
		switch {
		case clause == "trashed = false":
			checks = append(checks, func(it *mockDriveItem) bool { return !it.Trashed })
		case strings.HasPrefix(clause, "name = "):
			val, err := unquoteDriveString(strings.TrimPrefix(clause, "name = "))
			if err != nil {
				return nil, err
			}
			checks = append(checks, func(it *mockDriveItem) bool { return it.Name == val })
		case strings.HasPrefix(clause, "mimeType = "):
			val, err := unquoteDriveString(strings.TrimPrefix(clause, "mimeType = "))
			if err != nil {
				return nil, err
			}
			checks = append(checks, func(it *mockDriveItem) bool { return it.MimeType == val })
		case strings.HasPrefix(clause, "mimeType != "):
			val, err := unquoteDriveString(strings.TrimPrefix(clause, "mimeType != "))
			if err != nil {
				return nil, err
			}
			checks = append(checks, func(it *mockDriveItem) bool { return it.MimeType != val })
		case strings.HasSuffix(clause, " in parents"):
			rawVal := strings.TrimSpace(strings.TrimSuffix(clause, " in parents"))
			val, err := unquoteDriveString(rawVal)
			if err != nil {
				return nil, err
			}
			checks = append(checks, func(it *mockDriveItem) bool {
				if slices.Contains(it.Parents, val) {
					return true
				}
				// In Drive, top-level items in appDataFolder also match if parent == "appDataFolder"
				return false
			})
		default:
			return nil, fmt.Errorf("unsupported clause %q", clause)
		}
	}
	return func(it *mockDriveItem) bool {
		for _, chk := range checks {
			if !chk(it) {
				return false
			}
		}
		return true
	}, nil
}

func splitTopLevelAnd(q string) ([]string, error) {
	var parts []string
	var cur strings.Builder
	inQuote := false
	escaped := false
	for i := 0; i < len(q); i++ {
		ch := q[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if inQuote && ch == '\\' {
			cur.WriteByte(ch)
			escaped = true
			continue
		}
		if ch == '\'' {
			inQuote = !inQuote
			cur.WriteByte(ch)
			continue
		}
		if !inQuote && strings.HasPrefix(q[i:], " and ") {
			parts = append(parts, cur.String())
			cur.Reset()
			i += 4 // loop increments by 1 -> skips 5 chars " and "
			continue
		}
		cur.WriteByte(ch)
	}
	if inQuote {
		return nil, fmt.Errorf("unterminated quote in query %q", q)
	}
	parts = append(parts, cur.String())
	return parts, nil
}

func unquoteDriveString(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '\'' || s[len(s)-1] != '\'' {
		return "", fmt.Errorf("expected single-quoted string, got %q", s)
	}
	inner := s[1 : len(s)-1]
	var out strings.Builder
	escaped := false
	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if escaped {
			out.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		out.WriteByte(ch)
	}
	if escaped {
		return "", fmt.Errorf("dangling escape in %q", s)
	}
	return out.String(), nil
}

func TestGDrivePKCELoginAndTokenRefresh(t *testing.T) {
	const (
		clientID     = "test-client-id.apps.googleusercontent.com"
		clientSecret = "super-secret-client-value"
		initAccess   = "access-token-initial-secret"
		initRefresh  = "refresh-token-secret-xyz"
		refreshedAcc = "access-token-refreshed-secret"
	)

	var (
		mu              sync.Mutex
		capturedChlg    string
		refreshCalls    int
		omitRefreshResp bool
	)

	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			if got := r.Form.Get("client_id"); got != clientID {
				t.Errorf("token exchange client_id = %q, want %q", got, clientID)
			}
			if got := r.Form.Get("client_secret"); got != clientSecret {
				t.Errorf("token exchange client_secret = %q, want %q", got, clientSecret)
			}
			if got := r.Form.Get("code"); got != "auth-code-xyz" {
				t.Errorf("token exchange code = %q, want auth-code-xyz", got)
			}
			verifier := r.Form.Get("code_verifier")
			if len(verifier) < 43 || len(verifier) > 128 {
				t.Errorf("code_verifier len = %d, want 43..128", len(verifier))
			}
			sum := sha256.Sum256([]byte(verifier))
			wantChlg := base64.RawURLEncoding.EncodeToString(sum[:])
			mu.Lock()
			gotChlg := capturedChlg
			mu.Unlock()
			if wantChlg != gotChlg {
				t.Errorf("PKCE S256 mismatch: sha256(verifier)=%q != challenge=%q", wantChlg, gotChlg)
			}
			writeJSONResp(w, http.StatusOK, map[string]any{
				"access_token":  initAccess,
				"refresh_token": initRefresh,
				"token_type":    "Bearer",
				"scope":         gdrive.ScopeDriveFile,
				"expires_in":    3600,
			})
		case "refresh_token":
			if got := r.Form.Get("client_id"); got != clientID {
				t.Errorf("refresh client_id = %q, want %q", got, clientID)
			}
			if got := r.Form.Get("client_secret"); got != clientSecret {
				t.Errorf("refresh client_secret = %q, want %q", got, clientSecret)
			}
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
			writeJSONResp(w, http.StatusOK, resp)
		default:
			writeJSONResp(w, http.StatusBadRequest, map[string]any{
				"error":             "unsupported_grant_type",
				"error_description": "bad grant",
			})
		}
	}))
	defer oauthSrv.Close()

	tokenPath := filepath.Join(t.TempDir(), "creds", "gdrive-token.json")
	cfg := gdrive.OAuthConfig{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		Scope:        "drive.file",
		TokenFile:    tokenPath,
		AuthURL:      oauthSrv.URL + "/auth",
		TokenURL:     oauthSrv.URL + "/token",
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tok, err := gdrive.LoginPKCE(ctx, cfg, func(authURL string) {
		u, err := url.Parse(authURL)
		if err != nil {
			t.Errorf("parse authURL: %v", err)
			return
		}
		q := u.Query()
		if got := q.Get("response_type"); got != "code" {
			t.Errorf("authURL response_type = %q, want code", got)
		}
		if got := q.Get("code_challenge_method"); got != "S256" {
			t.Errorf("authURL code_challenge_method = %q, want S256", got)
		}
		if got := q.Get("access_type"); got != "offline" {
			t.Errorf("authURL access_type = %q, want offline", got)
		}
		if got := q.Get("prompt"); got != "consent" {
			t.Errorf("authURL prompt = %q, want consent", got)
		}
		if got := q.Get("scope"); got != gdrive.ScopeDriveFile {
			t.Errorf("authURL scope = %q, want %q", got, gdrive.ScopeDriveFile)
		}
		if got := q.Get("client_id"); got != clientID {
			t.Errorf("authURL client_id = %q, want %q", got, clientID)
		}
		redir := q.Get("redirect_uri")
		if !strings.HasPrefix(redir, "http://127.0.0.1:") || !strings.HasSuffix(redir, "/callback") {
			t.Errorf("redirect_uri = %q, want http://127.0.0.1:<port>/callback", redir)
		}
		mu.Lock()
		capturedChlg = q.Get("code_challenge")
		mu.Unlock()

		resp, err := http.Get(redir + "?code=auth-code-xyz&state=" + url.QueryEscape(q.Get("state")))
		if err != nil {
			t.Errorf("callback GET error = %v", err)
			return
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("callback status = %d, want 200", resp.StatusCode)
		}
	})
	if err != nil {
		t.Fatalf("LoginPKCE() error = %v", err)
	}
	if tok.AccessToken != initAccess || tok.RefreshToken != initRefresh {
		t.Fatalf("LoginPKCE() token mismatch: %+v", tok)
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
		t.Fatalf("token parent dir perm = %o, want 0700", perm)
	}

	// Simulate expired token on disk; verify APIStore transparently refreshes & preserves RefreshToken when omitted.
	mu.Lock()
	omitRefreshResp = true
	mu.Unlock()

	expiredTok := &gdrive.Token{
		AccessToken:  initAccess,
		RefreshToken: initRefresh,
		TokenType:    "Bearer",
		Scope:        gdrive.ScopeDriveFile,
		Expiry:       time.Now().Add(-5 * time.Minute),
	}
	if err := gdrive.SaveToken(tokenPath, expiredTok); err != nil {
		t.Fatalf("SaveToken(expired) error = %v", err)
	}

	driveSrv := newMockDriveServer(t, refreshedAcc)
	st, err := gdrive.NewAPIStore("gdrive-refresh-test", gdrive.APIConfig{
		OAuth:     cfg,
		BaseURL:   driveSrv.baseURL(),
		UploadURL: driveSrv.uploadURL(),
	})
	if err != nil {
		t.Fatalf("NewAPIStore() error = %v", err)
	}
	if err := st.Ping(ctx); err != nil {
		t.Fatalf("Ping() with expired token should auto-refresh, got error = %v", err)
	}
	mu.Lock()
	gotRefreshes := refreshCalls
	mu.Unlock()
	if gotRefreshes != 1 {
		t.Fatalf("refreshCalls = %d, want 1", gotRefreshes)
	}

	loaded, err := gdrive.LoadToken(tokenPath)
	if err != nil {
		t.Fatalf("LoadToken() after refresh error = %v", err)
	}
	if loaded.AccessToken != refreshedAcc {
		t.Fatalf("persisted AccessToken = %q, want %q", loaded.AccessToken, refreshedAcc)
	}
	if loaded.RefreshToken != initRefresh {
		t.Fatalf("persisted RefreshToken = %q, want preserved %q", loaded.RefreshToken, initRefresh)
	}

	// Also verify 401 retry once when server revokes token mid-session.
	driveSrv.setValidToken("access-after-401")
	oauthErrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		writeJSONResp(w, http.StatusBadRequest, map[string]any{
			"error":             "invalid_grant",
			"error_description": "echoed secret " + clientSecret + " and " + initRefresh,
		})
	}))
	defer oauthErrSrv.Close()

	_, err = gdrive.RefreshToken(ctx, gdrive.OAuthConfig{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		TokenURL:     oauthErrSrv.URL,
	}, initRefresh)
	if err == nil {
		t.Fatal("expected RefreshToken error on HTTP 400")
	}
	for _, secret := range []string{clientSecret, initRefresh, initAccess, refreshedAcc} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaked secret %q: %v", secret, err)
		}
	}

	// Invalid state on callback must be rejected.
	badCtx, badCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer badCancel()
	_, stateErr := gdrive.LoginPKCE(badCtx, cfg, func(authURL string) {
		u, _ := url.Parse(authURL)
		redir := u.Query().Get("redirect_uri")
		resp, err := http.Get(redir + "?code=abc&state=wrong-state")
		if err == nil {
			_ = resp.Body.Close()
		}
	})
	if stateErr == nil {
		t.Fatal("LoginPKCE with mismatched state must fail")
	}
}

func TestGDriveAPIStoreContract(t *testing.T) {
	for _, tc := range []struct {
		name           string
		scope          string
		prefix         string
		rootFolderName string
		expectedSpace  string
	}{
		{
			name:          "drive.file",
			scope:         "drive.file",
			expectedSpace: "drive",
		},
		{
			name:          "drive.appdata",
			scope:         "drive.appdata",
			expectedSpace: "appDataFolder",
		},
		{
			name:           "drive.file_with_prefix_and_quote",
			scope:          gdrive.ScopeDriveFile,
			prefix:         "workstation/bak",
			rootFolderName: "Bak's Guard",
			expectedSpace:  "drive",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const tokVal = "contract-valid-access-token"
			driveSrv := newMockDriveServer(t, tokVal)
			tokenFile := filepath.Join(t.TempDir(), "token.json")
			if err := gdrive.SaveToken(tokenFile, &gdrive.Token{
				AccessToken:  tokVal,
				RefreshToken: "contract-refresh",
				TokenType:    "Bearer",
				Scope:        tc.scope,
				Expiry:       time.Now().Add(time.Hour),
			}); err != nil {
				t.Fatalf("SaveToken() error = %v", err)
			}

			st, err := gdrive.NewAPIStore("gdrive-"+tc.name, gdrive.APIConfig{
				Prefix:         tc.prefix,
				RootFolderName: tc.rootFolderName,
				OAuth: gdrive.OAuthConfig{
					ClientID:  "cid",
					Scope:     tc.scope,
					TokenFile: tokenFile,
				},
				BaseURL:   driveSrv.baseURL(),
				UploadURL: driveSrv.uploadURL(),
			})
			if err != nil {
				t.Fatalf("NewAPIStore() error = %v", err)
			}
			if st.Type() != "gdrive" {
				t.Fatalf("Type() = %q, want gdrive", st.Type())
			}
			if _, ok := any(st).(store.AtomicLocker); ok {
				t.Fatal("APIStore must not implement store.AtomicLocker")
			}

			storetest.RunContract(t, st)

			if tc.expectedSpace == "drive" {
				wantRoot := tc.rootFolderName
				if wantRoot == "" {
					wantRoot = "BakGuard"
				}
				if got := driveSrv.countFoldersNamed(wantRoot, "root", "drive"); got != 1 {
					t.Fatalf("expected exactly 1 root folder %q under root, got %d", wantRoot, got)
				}
			} else {
				if got := driveSrv.countFoldersNamed("BakGuard", "appDataFolder", "appDataFolder"); got != 0 {
					t.Fatalf("drive.appdata should place keys directly under appDataFolder without BakGuard folder, got %d", got)
				}
			}
		})
	}

	t.Run("PaginationAndConcurrentFolderPutAnd401Retry", func(t *testing.T) {
		const (
			oldTok = "expired-on-server"
			newTok = "fresh-from-401-retry"
		)
		oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSONResp(w, http.StatusOK, map[string]any{
				"access_token": newTok,
				"token_type":   "Bearer",
				"expires_in":   3600,
			})
		}))
		defer oauthSrv.Close()

		driveSrv := newMockDriveServer(t, oldTok)
		driveSrv.listPageSize = 2

		tokenFile := filepath.Join(t.TempDir(), "token.json")
		if err := gdrive.SaveToken(tokenFile, &gdrive.Token{
			AccessToken:  oldTok,
			RefreshToken: "refresh-401",
			TokenType:    "Bearer",
			Expiry:       time.Now().Add(time.Hour),
		}); err != nil {
			t.Fatalf("SaveToken() error = %v", err)
		}

		st, err := gdrive.NewAPIStore("gdrive-concurrent", gdrive.APIConfig{
			OAuth: gdrive.OAuthConfig{
				ClientID:  "cid",
				Scope:     "drive.file",
				TokenFile: tokenFile,
				TokenURL:  oauthSrv.URL,
			},
			BaseURL:   driveSrv.baseURL(),
			UploadURL: driveSrv.uploadURL(),
		})
		if err != nil {
			t.Fatalf("NewAPIStore() error = %v", err)
		}

		ctx := context.Background()
		var wg sync.WaitGroup
		for i := range 6 {
			i := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				key := fmt.Sprintf("blobs/sha256/aa/bb/obj-%02d", i)
				payload := []byte(fmt.Sprintf("payload-%02d", i))
				if err := st.Put(ctx, key, bytes.NewReader(payload), int64(len(payload))); err != nil {
					t.Errorf("concurrent Put(%q) error = %v", key, err)
				}
			}()
		}
		wg.Wait()

		if got := driveSrv.countFoldersNamed("BakGuard", "root", "drive"); got != 1 {
			t.Fatalf("concurrent puts created %d BakGuard folders, want 1", got)
		}

		// Force server-side 401 and verify transparent retry on List (paginated) & Get.
		driveSrv.setValidToken(newTok)
		listed, err := st.List(ctx, "blobs/")
		if err != nil {
			t.Fatalf("List() after 401 error = %v", err)
		}
		if len(listed) != 6 {
			t.Fatalf("List() len = %d, want 6", len(listed))
		}
		if driveSrv.auth401Count.Load() == 0 {
			t.Fatal("expected at least one 401 response before retry")
		}

		rc, err := st.Get(ctx, "blobs/sha256/aa/bb/obj-03")
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		got, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil || string(got) != "payload-03" {
			t.Fatalf("Get() = %q, err = %v", got, err)
		}
	})
}

func TestGDriveResumableUploadLargePayload(t *testing.T) {
	const tokVal = "resumable-token"
	driveSrv := newMockDriveServer(t, tokVal)
	tokenFile := filepath.Join(t.TempDir(), "token.json")
	if err := gdrive.SaveToken(tokenFile, &gdrive.Token{
		AccessToken:  tokVal,
		RefreshToken: "refresh",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("SaveToken() error = %v", err)
	}

	// Default ResumableThreshold is 5 MiB; upload a 6 MiB + 123 byte payload.
	st, err := gdrive.NewAPIStore("gdrive-resumable", gdrive.APIConfig{
		OAuth: gdrive.OAuthConfig{
			ClientID:  "cid",
			TokenFile: tokenFile,
		},
		BaseURL:   driveSrv.baseURL(),
		UploadURL: driveSrv.uploadURL(),
	})
	if err != nil {
		t.Fatalf("NewAPIStore() error = %v", err)
	}

	ctx := context.Background()
	largeSize := (6 << 20) + 123
	largePayload := bytes.Repeat([]byte("A1B2C3D4"), largeSize/8+1)[:largeSize]
	for i := range 256 {
		largePayload[i*1024] = byte(i)
	}

	key := "blobs/sha256/01/02/large-blob"
	if err := st.Put(ctx, key, bytes.NewReader(largePayload), int64(len(largePayload))); err != nil {
		t.Fatalf("Put(large) error = %v", err)
	}
	if driveSrv.resumableHits.Load() != 1 {
		t.Fatalf("resumableHits = %d, want 1", driveSrv.resumableHits.Load())
	}
	if driveSrv.multipartHits.Load() != 0 {
		t.Fatalf("multipartHits = %d, want 0", driveSrv.multipartHits.Load())
	}
	if driveSrv.status308Hits.Load() == 0 {
		t.Fatal("expected HTTP 308 Resume Incomplete responses during multi-chunk resumable upload")
	}

	rc, err := st.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get(large) error = %v", err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("ReadAll(large) error = %v", err)
	}
	if !bytes.Equal(got, largePayload) {
		t.Fatalf("downloaded large payload mismatch (got len=%d, want len=%d)", len(got), len(largePayload))
	}

	// Verify overwrite of existing large payload via PATCH resumable upload and unknown size (-1).
	prevResumable := driveSrv.resumableHits.Load()
	updatedPayload := bytes.Repeat([]byte("Z9"), 512*1024) // 1 MiB with unknown size (-1) -> must trigger resumable!
	if err := st.Put(ctx, key, bytes.NewReader(updatedPayload), -1); err != nil {
		t.Fatalf("Put(unknown size) error = %v", err)
	}
	if driveSrv.resumableHits.Load() != prevResumable+1 {
		t.Fatalf("unknown-size Put must use resumable upload; resumableHits = %d, want %d", driveSrv.resumableHits.Load(), prevResumable+1)
	}

	rc2, err := st.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get(updated) error = %v", err)
	}
	got2, err := io.ReadAll(rc2)
	_ = rc2.Close()
	if err != nil {
		t.Fatalf("ReadAll(updated) error = %v", err)
	}
	if !bytes.Equal(got2, updatedPayload) {
		t.Fatalf("updated payload mismatch (got len=%d, want len=%d)", len(got2), len(updatedPayload))
	}

	// Verify errors.Is(err, store.ErrNotFound) on missing object.
	if _, err := st.Stat(ctx, "no/such/file"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Stat(missing) error = %v, want ErrNotFound", err)
	}

	// Verify multi-chunk unknown-size stream (3 MiB > 2 MiB chunk size) and 0-byte unknown-size stream.
	streamSize := (3 << 20) + 77
	streamPayload := bytes.Repeat([]byte("STREAM"), streamSize/6+1)[:streamSize]
	if err := st.Put(ctx, "streams/multi.bin", bytes.NewReader(streamPayload), -1); err != nil {
		t.Fatalf("Put(multi unknown size) error = %v", err)
	}
	rc3, err := st.Get(ctx, "streams/multi.bin")
	if err != nil {
		t.Fatalf("Get(multi unknown size) error = %v", err)
	}
	got3, err := io.ReadAll(rc3)
	_ = rc3.Close()
	if err != nil || !bytes.Equal(got3, streamPayload) {
		t.Fatalf("multi unknown-size mismatch: len=%d want=%d err=%v", len(got3), len(streamPayload), err)
	}

	if err := st.Put(ctx, "streams/empty.bin", bytes.NewReader(nil), -1); err != nil {
		t.Fatalf("Put(empty unknown size) error = %v", err)
	}
	emptyInfo, err := st.Stat(ctx, "streams/empty.bin")
	if err != nil || emptyInfo.Size != 0 {
		t.Fatalf("Stat(empty unknown size) = %+v, err = %v", emptyInfo, err)
	}
}

func TestGDriveDefaultClientCredentialsAndEdgeCases(t *testing.T) {
	origID, origSecret := gdrive.DefaultClientID, gdrive.DefaultClientSecret
	t.Cleanup(func() {
		gdrive.DefaultClientID = origID
		gdrive.DefaultClientSecret = origSecret
	})
	gdrive.DefaultClientID = "ldflags-default-id"
	gdrive.DefaultClientSecret = "ldflags-default-secret"

	var (
		mu             sync.Mutex
		seenClientIDs  []string
		seenSecrets    []string
		oauthCallCount int
	)
	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		oauthCallCount++
		seenClientIDs = append(seenClientIDs, r.Form.Get("client_id"))
		seenSecrets = append(seenSecrets, r.Form.Get("client_secret"))
		mu.Unlock()
		writeJSONResp(w, http.StatusOK, map[string]any{
			"access_token": "refreshed-default-tok",
			"token_type":   "Bearer",
			"expires_in":   3600,
		})
	}))
	defer oauthSrv.Close()

	ctx := context.Background()
	// 1. Empty ClientID/ClientSecret falls back to DefaultClientID/DefaultClientSecret.
	if _, err := gdrive.RefreshToken(ctx, gdrive.OAuthConfig{TokenURL: oauthSrv.URL}, "rt-1"); err != nil {
		t.Fatalf("RefreshToken(default) error = %v", err)
	}
	// 2. Explicit custom ClientID with empty ClientSecret must NOT inherit DefaultClientSecret.
	if _, err := gdrive.RefreshToken(ctx, gdrive.OAuthConfig{ClientID: "custom-client", TokenURL: oauthSrv.URL}, "rt-2"); err != nil {
		t.Fatalf("RefreshToken(custom) error = %v", err)
	}
	mu.Lock()
	if oauthCallCount != 2 {
		t.Fatalf("oauthCallCount = %d, want 2", oauthCallCount)
	}
	if seenClientIDs[0] != "ldflags-default-id" || seenSecrets[0] != "ldflags-default-secret" {
		t.Fatalf("default fallback got (%q, %q)", seenClientIDs[0], seenSecrets[0])
	}
	if seenClientIDs[1] != "custom-client" || seenSecrets[1] != "" {
		t.Fatalf("custom client leaked default secret: got (%q, %q)", seenClientIDs[1], seenSecrets[1])
	}
	mu.Unlock()

	// 3. Single-quote keys, non-trailing-slash prefix List, and stale parent folder cache recovery.
	const tokVal = "edge-valid-tok"
	driveSrv := newMockDriveServer(t, tokVal)
	tokenFile := filepath.Join(t.TempDir(), "token.json")
	if err := gdrive.SaveToken(tokenFile, &gdrive.Token{
		AccessToken:  tokVal,
		RefreshToken: "rt",
		Expiry:       time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("SaveToken() error = %v", err)
	}
	st, err := gdrive.NewAPIStore("gdrive-edge", gdrive.APIConfig{
		OAuth: gdrive.OAuthConfig{
			TokenFile: tokenFile,
		},
		BaseURL:   driveSrv.baseURL(),
		UploadURL: driveSrv.uploadURL(),
	})
	if err != nil {
		t.Fatalf("NewAPIStore() error = %v", err)
	}

	quotedKey := "dir'1/file'2.txt"
	if err := st.Put(ctx, quotedKey, bytes.NewReader([]byte("quoted-ok")), 9); err != nil {
		t.Fatalf("Put(quoted) error = %v", err)
	}
	if err := st.Put(ctx, "dir'10/other.txt", bytes.NewReader([]byte("other")), 5); err != nil {
		t.Fatalf("Put(dir'10) error = %v", err)
	}

	listedNoSlash, err := st.List(ctx, "dir'1")
	if err != nil {
		t.Fatalf("List(no slash) error = %v", err)
	}
	if len(listedNoSlash) != 2 {
		t.Fatalf("List(\"dir'1\") len = %d, want 2 (%+v)", len(listedNoSlash), listedNoSlash)
	}
	listedSlash, err := st.List(ctx, "dir'1/")
	if err != nil {
		t.Fatalf("List(slash) error = %v", err)
	}
	if len(listedSlash) != 1 || listedSlash[0].Key != quotedKey {
		t.Fatalf("List(\"dir'1/\") = %+v, want [%s]", listedSlash, quotedKey)
	}

	// Simulate external deletion of cached folder "dir'1", then Put again -> must recover seamlessly.
	driveSrv.deleteFoldersNamed("dir'1")
	if err := st.Put(ctx, "dir'1/recovered.txt", bytes.NewReader([]byte("recovered")), 9); err != nil {
		t.Fatalf("Put(after stale folder deleted) error = %v", err)
	}
	rc, err := st.Get(ctx, "dir'1/recovered.txt")
	if err != nil {
		t.Fatalf("Get(recovered) error = %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != "recovered" {
		t.Fatalf("Get(recovered) = %q, want recovered", got)
	}
}

type flakyTransport struct {
	base     http.RoundTripper
	failures atomic.Int32
	hits     atomic.Int64
}

func (f *flakyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	f.hits.Add(1)
	if req.Method == http.MethodPost && strings.Contains(req.URL.RawQuery, "uploadType=multipart") {
		if f.failures.Add(-1) >= 0 {
			return nil, io.ErrUnexpectedEOF
		}
	}
	return f.base.RoundTrip(req)
}

func TestAPIStoreTransportRetryAndParallelFolders(t *testing.T) {
	ctx := context.Background()
	driveSrv := newMockDriveServer(t, "tok-par")
	tokenFile := filepath.Join(t.TempDir(), "token.json")
	if err := gdrive.SaveToken(tokenFile, &gdrive.Token{
		AccessToken:  "tok-par",
		RefreshToken: "ref-par",
		Expiry:       time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("SaveToken: %v", err)
	}

	ft := &flakyTransport{base: http.DefaultTransport}
	ft.failures.Store(2)
	st, err := gdrive.NewAPIStore("gdrive-par", gdrive.APIConfig{
		OAuth:      gdrive.OAuthConfig{TokenFile: tokenFile},
		BaseURL:    driveSrv.baseURL(),
		UploadURL:  driveSrv.uploadURL(),
		HTTPClient: &http.Client{Transport: ft, Timeout: 10 * time.Second},
	})
	if err != nil {
		t.Fatalf("NewAPIStore: %v", err)
	}

	if err := st.Put(ctx, "retry/file.txt", bytes.NewReader([]byte("retry-ok")), 8); err != nil {
		t.Fatalf("Put with transient EOF failed: %v", err)
	}
	if driveSrv.multipartHits.Load() < 1 {
		t.Fatalf("expected multipart upload to succeed after retries")
	}

	// Parallel puts into distinct subdirectories sharing parent "blobs/sha256".
	const workers = 6
	errCh := make(chan error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			key := fmt.Sprintf("blobs/sha256/%02x/%02x/obj-%d", idx, idx+10, idx)
			data := fmt.Appendf(nil, "payload-%d", idx)
			if err := st.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("parallel Put failed: %v", err)
	}

	// Ensure shared "blobs" folder was created exactly once (no singleflight duplication).
	driveSrv.mu.Lock()
	blobsFolders := 0
	for _, item := range driveSrv.items {
		if !item.Trashed && item.MimeType == driveFolderMime && item.Name == "blobs" {
			blobsFolders++
		}
	}
	driveSrv.mu.Unlock()
	if blobsFolders != 1 {
		t.Fatalf("shared 'blobs' folder count = %d, want 1", blobsFolders)
	}
}
