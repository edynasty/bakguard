package webdav

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/local"
)

const (
	defaultHTTPTimeout = 60 * time.Second
	propfindBody       = `<?xml version="1.0" encoding="utf-8"?><D:propfind xmlns:D="DAV:"><D:prop><D:resourcetype/><D:getcontentlength/><D:getlastmodified/><D:getetag/></D:prop></D:propfind>`
)

// Config configures a WebDAV-backed store.Store and store.AtomicLocker.
type Config struct {
	Name        string
	Endpoint    string
	Prefix      string
	Username    string
	Password    string
	BearerToken string
	HTTPClient  *http.Client
}

// Store implements store.Store and store.AtomicLocker over WebDAV.
type Store struct {
	name         string
	endpoint     *url.URL
	endpointPath string
	prefix       string
	basePath     string
	username     string
	password     string
	bearerToken  string
	client       *http.Client
}

// New validates cfg and constructs a WebDAV Store.
func New(cfg Config) (*Store, error) {
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		return nil, fmt.Errorf("webdav store: name is required")
	}

	rawEndpoint := strings.TrimSpace(cfg.Endpoint)
	if rawEndpoint == "" {
		return nil, fmt.Errorf("webdav store: endpoint is required")
	}
	u, err := url.Parse(rawEndpoint)
	if err != nil {
		return nil, fmt.Errorf("webdav store: parse endpoint: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("webdav store: endpoint %q must be an http(s) URL with host", u.Redacted())
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""

	endpointPath := strings.TrimSuffix(u.Path, "/")
	prefix := strings.Trim(strings.TrimSpace(cfg.Prefix), "/")
	if prefix != "" {
		if err := store.ValidatePrefix(prefix); err != nil {
			return nil, fmt.Errorf("webdav store: invalid prefix: %w", err)
		}
	}

	basePath := endpointPath
	if prefix != "" {
		if basePath == "" {
			basePath = "/" + prefix
		} else {
			basePath = basePath + "/" + prefix
		}
	}

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout}
	}

	return &Store{
		name:         name,
		endpoint:     u,
		endpointPath: endpointPath,
		prefix:       prefix,
		basePath:     basePath,
		username:     cfg.Username,
		password:     cfg.Password,
		bearerToken:  strings.TrimSpace(cfg.BearerToken),
		client:       client,
	}, nil
}

// Name returns the configured store name.
func (s *Store) Name() string {
	return s.name
}

// Type returns "webdav".
func (s *Store) Type() string {
	return "webdav"
}

// Put writes r to key, creating parent collections via recursive MKCOL first.
func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	return s.put(ctx, key, r, size, false)
}

// PutIfAbsent creates key only if it does not already exist via If-None-Match: *.
func (s *Store) PutIfAbsent(ctx context.Context, key string, r io.Reader, size int64) error {
	return s.put(ctx, key, r, size, true)
}

func (s *Store) put(ctx context.Context, key string, r io.Reader, size int64, ifNoneMatch bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("webdav store: nil reader for key %q", key)
	}
	if err := store.ValidateKey(key); err != nil {
		return err
	}

	if err := s.ensureParentDirs(ctx, key); err != nil {
		return err
	}

	body := r
	if size == 0 {
		body = http.NoBody
	}
	req, err := s.newRequest(ctx, http.MethodPut, s.objectURL(key, false), body)
	if err != nil {
		return err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	if ifNoneMatch {
		req.Header.Set("If-None-Match", "*")
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("webdav store: put %q: %w", key, err)
	}
	defer drainAndClose(resp.Body)

	if ifNoneMatch && resp.StatusCode == http.StatusPreconditionFailed {
		return fmt.Errorf("%w: %s", store.ErrAlreadyExists, key)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return statusError("put", key, resp)
	}
	return nil
}

// Get opens key for reading, returning store.ErrNotFound if missing.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidateKey(key); err != nil {
		return nil, err
	}

	req, err := s.newRequest(ctx, http.MethodGet, s.objectURL(key, false), nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("webdav store: get %q: %w", key, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		drainAndClose(resp.Body)
		return nil, fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := statusError("get", key, resp)
		drainAndClose(resp.Body)
		return nil, err
	}
	return resp.Body, nil
}

// Stat returns metadata for key via HEAD, falling back to PROPFIND Depth: 0 if needed.
func (s *Store) Stat(ctx context.Context, key string) (store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return store.ObjectInfo{}, err
	}
	if err := store.ValidateKey(key); err != nil {
		return store.ObjectInfo{}, err
	}

	req, err := s.newRequest(ctx, http.MethodHead, s.objectURL(key, false), nil)
	if err != nil {
		return store.ObjectInfo{}, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return store.ObjectInfo{}, fmt.Errorf("webdav store: stat %q: %w", key, err)
	}
	drainAndClose(resp.Body)

	switch resp.StatusCode {
	case http.StatusNotFound:
		return store.ObjectInfo{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return s.statPropfind(ctx, key)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return store.ObjectInfo{}, statusError("stat", key, resp)
	}

	modTime, err := parseDAVTime(resp.Header.Get("Last-Modified"))
	if resp.ContentLength < 0 || err != nil {
		info, pfErr := s.statPropfind(ctx, key)
		if pfErr == nil {
			return info, nil
		}
		if err != nil {
			modTime = time.Now().UTC()
		}
	}
	return store.ObjectInfo{
		Key:     key,
		Size:    max(0, resp.ContentLength),
		ModTime: modTime,
		ETag:    strings.Trim(resp.Header.Get("ETag"), `"`),
	}, nil
}

func (s *Store) statPropfind(ctx context.Context, key string) (store.ObjectInfo, error) {
	items, err := s.propfind(ctx, s.objectURL(key, false), "0")
	if err != nil {
		return store.ObjectInfo{}, err
	}
	if items == nil {
		return store.ObjectInfo{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	for _, it := range items {
		if it.isDir {
			return store.ObjectInfo{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
		}
		if it.rel == key || len(items) == 1 {
			return store.ObjectInfo{
				Key:     key,
				Size:    it.size,
				ModTime: it.modTime,
				ETag:    it.etag,
			}, nil
		}
	}
	return store.ObjectInfo{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
}

// List recursively walks collections under prefix using PROPFIND Depth: 1.
func (s *Store) List(ctx context.Context, prefix string) ([]store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidatePrefix(prefix); err != nil {
		return nil, err
	}

	startRel := startDirForPrefix(prefix)
	type queueItem struct {
		rel string
	}
	queue := []queueItem{{rel: startRel}}
	visited := make(map[string]bool)
	var out []store.ObjectInfo

	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cur := queue[0]
		queue = queue[1:]
		if visited[cur.rel] {
			continue
		}
		visited[cur.rel] = true

		dirURL := s.dirURL(cur.rel)
		entries, err := s.propfind(ctx, dirURL, "1")
		if err != nil {
			return nil, fmt.Errorf("webdav store: list %q: %w", prefix, err)
		}
		if entries == nil {
			continue
		}

		for _, entry := range entries {
			if entry.rel == cur.rel {
				continue
			}
			if cur.rel != "" && !strings.HasPrefix(entry.rel, cur.rel+"/") {
				continue
			}
			if entry.isDir {
				if local.DirMayMatchPrefix(entry.rel, prefix) && !visited[entry.rel] {
					queue = append(queue, queueItem{rel: entry.rel})
				}
				continue
			}
			if local.IsTempName(path.Base(entry.rel)) {
				continue
			}
			if prefix != "" && !strings.HasPrefix(entry.rel, prefix) {
				continue
			}
			out = append(out, store.ObjectInfo{
				Key:     entry.rel,
				Size:    entry.size,
				ModTime: entry.modTime,
				ETag:    entry.etag,
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].Key < out[j].Key
	})
	return out, nil
}

// Delete removes key, returning store.ErrNotFound if it does not exist.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := store.ValidateKey(key); err != nil {
		return err
	}

	req, err := s.newRequest(ctx, http.MethodDelete, s.objectURL(key, false), nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("webdav store: delete %q: %w", key, err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return statusError("delete", key, resp)
	}
	return nil
}

// Ping checks WebDAV reachability and authentication against the configured endpoint.
func (s *Store) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	pingURL := s.urlFromFullPath(s.endpointPath, true)
	req, err := s.newRequest(ctx, "PROPFIND", pingURL, strings.NewReader(propfindBody))
	if err != nil {
		return err
	}
	req.Header.Set("Depth", "0")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("webdav store: ping: %w", err)
	}
	drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusMultiStatus || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	if resp.StatusCode == http.StatusMethodNotAllowed {
		optReq, optErr := s.newRequest(ctx, http.MethodOptions, pingURL, nil)
		if optErr != nil {
			return optErr
		}
		optResp, optErr := s.client.Do(optReq)
		if optErr != nil {
			return fmt.Errorf("webdav store: ping options: %w", optErr)
		}
		drainAndClose(optResp.Body)
		if optResp.StatusCode >= 200 && optResp.StatusCode < 300 {
			return nil
		}
		return statusError("ping", "", optResp)
	}
	return statusError("ping", "", resp)
}

func (s *Store) ensureParentDirs(ctx context.Context, key string) error {
	var dirs []string
	cur := s.endpointPath

	if s.prefix != "" {
		for _, seg := range strings.Split(s.prefix, "/") {
			cur = joinURLPath(cur, seg)
			dirs = append(dirs, cur)
		}
	}
	parent := path.Dir(key)
	if parent != "." && parent != "" {
		for _, seg := range strings.Split(parent, "/") {
			cur = joinURLPath(cur, seg)
			dirs = append(dirs, cur)
		}
	}

	for _, dirPath := range dirs {
		req, err := s.newRequest(ctx, "MKCOL", s.urlFromFullPath(dirPath, true), nil)
		if err != nil {
			return err
		}
		resp, err := s.client.Do(req)
		if err != nil {
			return fmt.Errorf("webdav store: mkcol %q: %w", dirPath, err)
		}
		drainAndClose(resp.Body)

		if resp.StatusCode == http.StatusMethodNotAllowed || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
			continue
		}
		return statusError("mkcol", dirPath, resp)
	}
	return nil
}

type davEntry struct {
	rel     string
	isDir   bool
	size    int64
	modTime time.Time
	etag    string
}

type multistatusXML struct {
	Responses []responseXML `xml:"response"`
}

type responseXML struct {
	Href      string        `xml:"href"`
	Propstats []propstatXML `xml:"propstat"`
}

type propstatXML struct {
	Prop   propXML `xml:"prop"`
	Status string  `xml:"status"`
}

type propXML struct {
	ResourceType  *resourceTypeXML `xml:"resourcetype"`
	ContentLength string           `xml:"getcontentlength"`
	LastModified  string           `xml:"getlastmodified"`
	ETag          string           `xml:"getetag"`
}

type resourceTypeXML struct {
	Collection *struct{} `xml:"collection"`
}

func (s *Store) propfind(ctx context.Context, targetURL, depth string) ([]davEntry, error) {
	req, err := s.newRequest(ctx, "PROPFIND", targetURL, strings.NewReader(propfindBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", depth)
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("propfind: %w", err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusMultiStatus && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return nil, statusError("propfind", redactRawURL(targetURL), resp)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("read propfind body: %w", err)
	}
	var ms multistatusXML
	if err := xml.Unmarshal(raw, &ms); err != nil {
		return nil, fmt.Errorf("decode propfind xml: %w", err)
	}

	entries := make([]davEntry, 0, len(ms.Responses))
	for _, r := range ms.Responses {
		rel, ok := s.relFromHref(r.Href)
		if !ok {
			continue
		}
		prop, ok := selectOKProp(r.Propstats)
		if !ok {
			continue
		}
		isDir := (prop.ResourceType != nil && prop.ResourceType.Collection != nil) ||
			(prop.ResourceType == nil && strings.HasSuffix(strings.TrimSpace(r.Href), "/"))

		var sz int64
		if lenStr := strings.TrimSpace(prop.ContentLength); lenStr != "" {
			if parsed, parseErr := strconv.ParseInt(lenStr, 10, 64); parseErr == nil && parsed >= 0 {
				sz = parsed
			}
		}
		modTime, _ := parseDAVTime(prop.LastModified)
		entries = append(entries, davEntry{
			rel:     rel,
			isDir:   isDir,
			size:    sz,
			modTime: modTime,
			etag:    strings.Trim(strings.TrimSpace(prop.ETag), `"`),
		})
	}
	return entries, nil
}

func selectOKProp(propstats []propstatXML) (propXML, bool) {
	for _, ps := range propstats {
		st := strings.TrimSpace(ps.Status)
		if st == "" || strings.Contains(st, " 200 ") {
			return ps.Prop, true
		}
	}
	if len(propstats) > 0 {
		return propstats[0].Prop, true
	}
	return propXML{}, false
}

func (s *Store) relFromHref(rawHref string) (string, bool) {
	trimmed := strings.TrimSpace(rawHref)
	if trimmed == "" {
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	p := strings.TrimSuffix(u.Path, "/")
	base := strings.TrimSuffix(s.basePath, "/")
	if base != "" {
		if p == base {
			return "", true
		}
		if !strings.HasPrefix(p, base+"/") {
			return "", false
		}
		p = strings.TrimPrefix(p, base)
	}
	return strings.Trim(p, "/"), true
}

func (s *Store) newRequest(ctx context.Context, method, rawURL string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, fmt.Errorf("webdav store: build request: %w", err)
	}
	if s.bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+s.bearerToken)
	} else if s.username != "" || s.password != "" {
		req.SetBasicAuth(s.username, s.password)
	}
	return req, nil
}

func (s *Store) objectURL(key string, isDir bool) string {
	fullPath := joinURLPath(s.basePath, key)
	return s.urlFromFullPath(fullPath, isDir)
}

func (s *Store) dirURL(relDir string) string {
	if relDir == "" {
		return s.urlFromFullPath(s.basePath, true)
	}
	return s.objectURL(relDir, true)
}

func (s *Store) urlFromFullPath(fullPath string, trailingSlash bool) string {
	u := *s.endpoint
	p := fullPath
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if trailingSlash && !strings.HasSuffix(p, "/") {
		p += "/"
	}
	u.Path = p
	u.RawPath = ""
	return u.String()
}

func joinURLPath(base, rel string) string {
	base = strings.TrimSuffix(base, "/")
	rel = strings.Trim(rel, "/")
	if rel == "" {
		if base == "" {
			return "/"
		}
		return base
	}
	if base == "" {
		return "/" + rel
	}
	return base + "/" + rel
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

func parseDAVTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, fmt.Errorf("empty timestamp")
	}
	layouts := []string{
		http.TimeFormat,
		time.RFC1123,
		time.RFC1123Z,
		time.RFC850,
		time.ANSIC,
		time.RFC3339Nano,
		time.RFC3339,
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp %q", raw)
}

func redactRawURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "<invalid-url>"
	}
	return u.Redacted()
}

func statusError(op, key string, resp *http.Response) error {
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	msg := strings.TrimSpace(string(bytes.TrimSpace(snippet)))
	if key != "" {
		if msg != "" {
			return fmt.Errorf("webdav store: %s %q: HTTP %d: %s", op, key, resp.StatusCode, msg)
		}
		return fmt.Errorf("webdav store: %s %q: HTTP %d", op, key, resp.StatusCode)
	}
	if msg != "" {
		return fmt.Errorf("webdav store: %s: HTTP %d: %s", op, resp.StatusCode, msg)
	}
	return fmt.Errorf("webdav store: %s: HTTP %d", op, resp.StatusCode)
}

func drainAndClose(rc io.ReadCloser) {
	if rc == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(rc, 64<<10))
	_ = rc.Close()
}
