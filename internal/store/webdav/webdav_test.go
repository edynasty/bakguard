package webdav_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/storetest"
	"github.com/edynasty/bakguard/internal/store/webdav"
)

type davFile struct {
	data    []byte
	modTime time.Time
	etag    string
}

type mockWebDAVServer struct {
	mu          sync.Mutex
	basePrefix  string
	authHeader  string
	rejectHEAD  bool
	collections map[string]struct{}
	files       map[string]davFile
	seq         int
}

func newMockWebDAVServer(t *testing.T, basePrefix, authHeader string) (*httptest.Server, *mockWebDAVServer) {
	t.Helper()
	m := &mockWebDAVServer{
		basePrefix: strings.TrimSuffix(basePrefix, "/"),
		authHeader: authHeader,
		collections: map[string]struct{}{
			"": {},
		},
		files: make(map[string]davFile),
	}
	srv := httptest.NewServer(http.HandlerFunc(m.serveHTTP))
	t.Cleanup(srv.Close)
	return srv, m
}

func (m *mockWebDAVServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if m.authHeader != "" && r.Header.Get("Authorization") != m.authHeader {
		w.Header().Set("WWW-Authenticate", `Basic realm="webdav"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	reqPath := r.URL.Path
	if m.basePrefix != "" {
		if reqPath != m.basePrefix && !strings.HasPrefix(reqPath, m.basePrefix+"/") {
			http.NotFound(w, r)
			return
		}
		reqPath = strings.TrimPrefix(reqPath, m.basePrefix)
	}
	rel := strings.Trim(reqPath, "/")

	m.mu.Lock()
	defer m.mu.Unlock()

	switch r.Method {
	case http.MethodOptions:
		w.Header().Set("DAV", "1, 2")
		w.Header().Set("Allow", "OPTIONS, GET, HEAD, PUT, DELETE, MKCOL, PROPFIND")
		w.WriteHeader(http.StatusOK)

	case "MKCOL":
		if rel == "" {
			http.Error(w, "already exists", http.StatusMethodNotAllowed)
			return
		}
		if _, ok := m.collections[rel]; ok {
			http.Error(w, "already exists", http.StatusMethodNotAllowed)
			return
		}
		if _, ok := m.files[rel]; ok {
			http.Error(w, "conflict with file", http.StatusMethodNotAllowed)
			return
		}
		parent := path.Dir(rel)
		if parent == "." {
			parent = ""
		}
		if _, ok := m.collections[parent]; !ok {
			http.Error(w, "missing parent collection", http.StatusConflict)
			return
		}
		m.collections[rel] = struct{}{}
		w.WriteHeader(http.StatusCreated)

	case http.MethodPut:
		if rel == "" {
			http.Error(w, "cannot put root collection", http.StatusConflict)
			return
		}
		parent := path.Dir(rel)
		if parent == "." {
			parent = ""
		}
		if _, ok := m.collections[parent]; !ok {
			http.Error(w, "missing parent collection", http.StatusConflict)
			return
		}
		if _, isDir := m.collections[rel]; isDir {
			http.Error(w, "target is collection", http.StatusConflict)
			return
		}
		_, exists := m.files[rel]
		if r.Header.Get("If-None-Match") == "*" && exists {
			http.Error(w, "precondition failed", http.StatusPreconditionFailed)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read error", http.StatusBadRequest)
			return
		}
		m.seq++
		etag := fmt.Sprintf(`"dav-%d"`, m.seq)
		m.files[rel] = davFile{
			data:    body,
			modTime: time.Now().UTC().Truncate(time.Second),
			etag:    etag,
		}
		w.Header().Set("ETag", etag)
		if exists {
			w.WriteHeader(http.StatusNoContent)
		} else {
			w.WriteHeader(http.StatusCreated)
		}

	case http.MethodGet, http.MethodHead:
		if r.Method == http.MethodHead && m.rejectHEAD {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		f, ok := m.files[rel]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(f.data)))
		w.Header().Set("Last-Modified", f.modTime.UTC().Format(http.TimeFormat))
		w.Header().Set("ETag", f.etag)
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(f.data)
		}

	case http.MethodDelete:
		if _, ok := m.files[rel]; ok {
			delete(m.files, rel)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)

	case "PROPFIND":
		depth := r.Header.Get("Depth")
		if depth == "" {
			depth = "0"
		}
		_, isDir := m.collections[rel]
		fileObj, isFile := m.files[rel]
		if !isDir && !isFile {
			http.NotFound(w, r)
			return
		}

		type prop struct {
			XMLName       xml.Name `xml:"d:prop"`
			ResourceType  string   `xml:"d:resourcetype,omitempty"`
			ContentLength *int64   `xml:"d:getcontentlength,omitempty"`
			LastModified  string   `xml:"d:getlastmodified,omitempty"`
			ETag          string   `xml:"d:getetag,omitempty"`
		}
		var responses []string
		addResp := func(itemRel string, dir bool, f davFile) {
			rawHref := m.basePrefix + "/"
			if itemRel != "" {
				rawHref = m.basePrefix + "/" + itemRel
				if dir {
					rawHref += "/"
				}
			}
			escapedHref := (&url.URL{Path: rawHref}).EscapedPath()
			if dir {
				responses = append(responses, fmt.Sprintf(
					`<d:response><d:href>%s</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`,
					xmlEscape(escapedHref),
				))
				return
			}
			responses = append(responses, fmt.Sprintf(
				`<d:response><d:href>%s</d:href><d:propstat><d:prop><d:resourcetype/><d:getcontentlength>%d</d:getcontentlength><d:getlastmodified>%s</d:getlastmodified><d:getetag>%s</d:getetag></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`,
				xmlEscape(escapedHref),
				len(f.data),
				f.modTime.UTC().Format(http.TimeFormat),
				xmlEscape(f.etag),
			))
		}

		addResp(rel, isDir, fileObj)
		if isDir && depth == "1" {
			prefix := ""
			if rel != "" {
				prefix = rel + "/"
			}
			var childDirs []string
			for c := range m.collections {
				if c == "" || c == rel {
					continue
				}
				if strings.HasPrefix(c, prefix) {
					rest := strings.TrimPrefix(c, prefix)
					if !strings.Contains(rest, "/") {
						childDirs = append(childDirs, c)
					}
				}
			}
			sort.Strings(childDirs)
			for _, c := range childDirs {
				addResp(c, true, davFile{})
			}

			var childFiles []string
			for k := range m.files {
				if strings.HasPrefix(k, prefix) {
					rest := strings.TrimPrefix(k, prefix)
					if !strings.Contains(rest, "/") {
						childFiles = append(childFiles, k)
					}
				}
			}
			sort.Strings(childFiles)
			for _, k := range childFiles {
				addResp(k, false, m.files[k])
			}
		}

		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:">%s</d:multistatus>`, strings.Join(responses, ""))

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func TestWebDAVStoreContract(t *testing.T) {
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:s3cr3t"))
	srv, mock := newMockWebDAVServer(t, "/dav", auth)

	s, err := webdav.New(webdav.Config{
		Name:     "nutstore",
		Endpoint: srv.URL + "/dav",
		Prefix:   "bakguard/repo",
		Username: "alice",
		Password: "s3cr3t",
	})
	if err != nil {
		t.Fatalf("webdav.New() error = %v", err)
	}
	if s.Type() != "webdav" {
		t.Fatalf("Type() = %q, want %q", s.Type(), "webdav")
	}

	storetest.RunContract(t, s)

	// Verify URL-escaped keys and temp-file filtering.
	ctx := context.Background()
	specialKey := "folder with spaces/file #1.txt"
	if err := s.Put(ctx, specialKey, bytes.NewReader([]byte("special")), 7); err != nil {
		t.Fatalf("Put(specialKey) error = %v", err)
	}
	rc, err := s.Get(ctx, specialKey)
	if err != nil {
		t.Fatalf("Get(specialKey) error = %v", err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || string(got) != "special" {
		t.Fatalf("Get(specialKey) = %q, %v", got, err)
	}

	mock.mu.Lock()
	mock.files["bakguard/repo/.bakguard-tmp-leftover"] = davFile{data: []byte("x"), modTime: time.Now().UTC()}
	mock.mu.Unlock()

	objs, err := s.List(ctx, "")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	foundSpecial := false
	for _, obj := range objs {
		if strings.Contains(obj.Key, ".bakguard-tmp-") {
			t.Fatalf("List() leaked temp file %q", obj.Key)
		}
		if obj.Key == specialKey {
			foundSpecial = true
		}
	}
	if !foundSpecial {
		t.Fatalf("List() missing %q in %+v", specialKey, objs)
	}
}

func TestWebDAVBearerAuthAndHEADFallback(t *testing.T) {
	srv, mock := newMockWebDAVServer(t, "/remote.php/dav/files/u", "Bearer tok-123")
	mock.rejectHEAD = true

	s, err := webdav.New(webdav.Config{
		Name:        "nextcloud",
		Endpoint:    srv.URL + "/remote.php/dav/files/u",
		BearerToken: "tok-123",
	})
	if err != nil {
		t.Fatalf("webdav.New() error = %v", err)
	}

	ctx := context.Background()
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("Ping() error = %v", err)
	}
	if err := s.Put(ctx, "a/b.bin", bytes.NewReader([]byte("hello")), 5); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	info, err := s.Stat(ctx, "a/b.bin")
	if err != nil {
		t.Fatalf("Stat() with PROPFIND fallback error = %v", err)
	}
	if info.Size != 5 || info.Key != "a/b.bin" || info.ModTime.IsZero() {
		t.Fatalf("Stat() = %+v, unexpected", info)
	}
	if _, err := s.Stat(ctx, "a/missing.bin"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Stat(missing) = %v, want ErrNotFound", err)
	}
}

func TestWebDAVEndpointUserinfoRedacted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected Authorization header %q from Endpoint userinfo", r.Header.Get("Authorization"))
		}
		http.Error(w, "backend failure", http.StatusInternalServerError)
	}))
	defer srv.Close()

	secretEndpoint := strings.Replace(srv.URL, "http://", "http://alice:dav-endpoint-secret@", 1)
	s, err := webdav.New(webdav.Config{
		Name:     "redacted-dav",
		Endpoint: secretEndpoint,
		Prefix:   "repo",
	})
	if err != nil {
		t.Fatalf("webdav.New() error = %v", err)
	}

	ctx := context.Background()
	if pingErr := s.Ping(ctx); pingErr == nil {
		t.Fatal("Ping() = nil, want error")
	} else if strings.Contains(pingErr.Error(), "dav-endpoint-secret") {
		t.Fatalf("Ping() leaked endpoint password: %v", pingErr)
	}

	if _, listErr := s.List(ctx, ""); listErr == nil {
		t.Fatal("List() = nil, want error")
	} else if strings.Contains(listErr.Error(), "dav-endpoint-secret") {
		t.Fatalf("List() leaked endpoint password: %v", listErr)
	}
}
