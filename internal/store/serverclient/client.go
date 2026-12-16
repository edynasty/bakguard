package serverclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/store"
)

const defaultHTTPTimeout = 60 * time.Second

// Config configures an HTTP(S) client store talking to bakguard server API v1.
type Config struct {
	Name        string
	Endpoint    string
	BearerToken string
	Prefix      string
	HTTPClient  *http.Client
}

// Stats captures server storage and indexing metrics returned by GET /api/v1/stats.
type Stats struct {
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

// Client implements store.Store over bakguard server HTTP API v1 plus cross-machine snapshot search.
// Client intentionally does not implement store.AtomicLocker because server GC runs server-side.
type Client struct {
	name        string
	endpoint    *url.URL
	basePath    string
	rawBasePath string
	bearerToken string
	prefix      string
	httpClient  *http.Client
}

// New validates cfg and constructs a bakguard server store Client.
func New(cfg Config) (*Client, error) {
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		return nil, errors.New("serverclient: name is required")
	}

	rawEndpoint := strings.TrimSpace(cfg.Endpoint)
	if rawEndpoint == "" {
		return nil, errors.New("serverclient: endpoint is required")
	}
	u, err := url.Parse(rawEndpoint)
	if err != nil {
		return nil, fmt.Errorf("serverclient: parse endpoint: %s", config.Redact(err.Error(), cfg.BearerToken))
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("serverclient: endpoint %q must be an http(s) URL with host", u.Redacted())
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""

	prefix := strings.Trim(strings.TrimSpace(cfg.Prefix), "/")
	if prefix != "" {
		if err := store.ValidatePrefix(prefix); err != nil {
			return nil, fmt.Errorf("serverclient: invalid prefix: %w", err)
		}
	}

	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: defaultHTTPTimeout}
	}

	return &Client{
		name:        name,
		endpoint:    u,
		basePath:    strings.TrimSuffix(u.Path, "/"),
		rawBasePath: strings.TrimSuffix(u.EscapedPath(), "/"),
		bearerToken: strings.TrimSpace(cfg.BearerToken),
		prefix:      prefix,
		httpClient:  hc,
	}, nil
}

// Name returns the configured store name.
func (c *Client) Name() string {
	return c.name
}

// Type returns "server".
func (c *Client) Type() string {
	return "server"
}

// Put uploads r to the appropriate /api/v1 endpoint for key.
func (c *Client) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("serverclient: nil reader for key %q", key)
	}
	targetURL, err := c.keyURL(key)
	if err != nil {
		return err
	}

	body := r
	if size == 0 {
		body = http.NoBody
	}
	req, err := c.newRequest(ctx, http.MethodPut, targetURL, body)
	if err != nil {
		return err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	req.Header.Set("Content-Type", "application/octet-stream")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return c.redactError(fmt.Errorf("serverclient: put %q: %w", key, err))
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return c.statusError("put", key, resp)
	}
	return nil
}

// Get downloads key from the server, returning store.ErrNotFound on 404.
func (c *Client) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	targetURL, err := c.keyURL(key)
	if err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, c.redactError(fmt.Errorf("serverclient: get %q: %w", key, err))
	}
	if resp.StatusCode == http.StatusNotFound {
		drainAndClose(resp.Body)
		return nil, fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := c.statusError("get", key, resp)
		drainAndClose(resp.Body)
		return nil, err
	}
	return resp.Body, nil
}

// Stat checks metadata for key via HEAD, returning store.ErrNotFound on 404.
func (c *Client) Stat(ctx context.Context, key string) (store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return store.ObjectInfo{}, err
	}
	targetURL, err := c.keyURL(key)
	if err != nil {
		return store.ObjectInfo{}, err
	}
	req, err := c.newRequest(ctx, http.MethodHead, targetURL, nil)
	if err != nil {
		return store.ObjectInfo{}, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return store.ObjectInfo{}, c.redactError(fmt.Errorf("serverclient: stat %q: %w", key, err))
	}
	drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusNotFound {
		return store.ObjectInfo{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return store.ObjectInfo{}, c.statusError("stat", key, resp)
	}

	modTime, err := parseHTTPTime(resp.Header.Get("Last-Modified"))
	if err != nil {
		modTime = time.Now().UTC()
	}
	sz := max(0, resp.ContentLength)
	if resp.Header.Get("X-Bakguard-Streamed") == "true" {
		sz = -1
	}
	return store.ObjectInfo{
		Key:     key,
		Size:    sz,
		ModTime: modTime,
		ETag:    strings.Trim(resp.Header.Get("ETag"), `"`),
	}, nil
}

// List enumerates objects matching prefix, sorted lexicographically by Key.
func (c *Client) List(ctx context.Context, prefix string) ([]store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidatePrefix(prefix); err != nil {
		return nil, err
	}

	if c.prefix != "" {
		fullPrefix := c.prefix + "/"
		if prefix != "" {
			fullPrefix += prefix
		}
		items, err := c.listEndpoint(ctx, "/api/v1/objects", fullPrefix)
		if err != nil {
			return nil, err
		}
		strip := c.prefix + "/"
		out := make([]store.ObjectInfo, 0, len(items))
		for _, it := range items {
			if !strings.HasPrefix(it.Key, strip) {
				continue
			}
			it.Key = strings.TrimPrefix(it.Key, strip)
			if prefix == "" || strings.HasPrefix(it.Key, prefix) {
				out = append(out, it)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
		return out, nil
	}

	seen := make(map[string]store.ObjectInfo)
	addItems := func(items []store.ObjectInfo) {
		for _, it := range items {
			if prefix != "" && !strings.HasPrefix(it.Key, prefix) {
				continue
			}
			seen[it.Key] = it
		}
	}

	if prefix == "" || strings.HasPrefix(cas.RepoConfigKey, prefix) {
		info, err := c.Stat(ctx, cas.RepoConfigKey)
		if err == nil {
			addItems([]store.ObjectInfo{info})
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}

	if prefix == "" || strings.HasPrefix(prefix, "blobs/") || strings.HasPrefix("blobs/sha256/", prefix) {
		items, err := c.listEndpoint(ctx, "/api/v1/blobs", prefix)
		if err != nil {
			return nil, err
		}
		addItems(items)
	}

	if prefix == "" || strings.HasPrefix(prefix, "manifests/") || strings.HasPrefix("manifests/", prefix) {
		items, err := c.listEndpoint(ctx, "/api/v1/manifests", prefix)
		if err != nil {
			return nil, err
		}
		addItems(items)
	}

	if canMatchNonReservedObject(prefix) {
		items, err := c.listEndpoint(ctx, "/api/v1/objects", prefix)
		if err != nil {
			return nil, err
		}
		addItems(items)
	}

	out := make([]store.ObjectInfo, 0, len(seen))
	for _, it := range seen {
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

// Delete removes key from the server, returning store.ErrNotFound on 404.
func (c *Client) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	targetURL, err := c.keyURL(key)
	if err != nil {
		return err
	}
	req, err := c.newRequest(ctx, http.MethodDelete, targetURL, nil)
	if err != nil {
		return err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return c.redactError(fmt.Errorf("serverclient: delete %q: %w", key, err))
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return c.statusError("delete", key, resp)
	}
	return nil
}

// Ping verifies server reachability and Bearer token authentication against GET /api/v1/stats.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.Stats(ctx)
	return err
}

// Stats queries server storage and indexing metrics via GET /api/v1/stats.
func (c *Client) Stats(ctx context.Context) (*Stats, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, http.MethodGet, c.apiURL("/api/v1/stats", "/api/v1/stats", nil), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, c.redactError(fmt.Errorf("serverclient: stats: %w", err))
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, c.statusError("stats", "", resp)
	}
	var st Stats
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&st); err != nil {
		return nil, c.redactError(fmt.Errorf("serverclient: decode stats: %w", err))
	}
	return &st, nil
}

// SearchSnapshots performs cross-machine indexed snapshot search via GET /api/v1/snapshots.
func (c *Client) SearchSnapshots(ctx context.Context, q catalog.FindQuery) ([]catalog.SnapshotSummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	params := url.Values{}
	if q.Query != "" {
		params.Set("q", q.Query)
	}
	if q.PathPrefix != "" {
		params.Set("path", q.PathPrefix)
	}
	if q.PathGlob != "" {
		params.Set("glob", q.PathGlob)
	}
	if q.Project != "" {
		params.Set("project", q.Project)
	}
	if q.HostID != "" {
		params.Set("host", q.HostID)
	}
	if q.Actor != "" {
		params.Set("actor", q.Actor)
	}
	if q.Tag != "" {
		params.Set("tag", q.Tag)
	}
	if q.RetentionClass != "" {
		params.Set("class", string(q.RetentionClass))
	}
	if q.ContentHash != "" {
		params.Set("hash", q.ContentHash)
	}
	if q.Sensitive != nil {
		params.Set("sensitive", strconv.FormatBool(*q.Sensitive))
	}
	if q.HasLocalBlobs != nil {
		params.Set("has_local_blobs", strconv.FormatBool(*q.HasLocalBlobs))
	}
	if !q.Since.IsZero() {
		params.Set("since", q.Since.UTC().Format(time.RFC3339Nano))
	}
	if !q.Until.IsZero() {
		params.Set("until", q.Until.UTC().Format(time.RFC3339Nano))
	}
	if q.Remote != "" {
		params.Set("remote", q.Remote)
	}
	if q.Limit > 0 {
		params.Set("limit", strconv.Itoa(q.Limit))
	}

	req, err := c.newRequest(ctx, http.MethodGet, c.apiURL("/api/v1/snapshots", "/api/v1/snapshots", params), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, c.redactError(fmt.Errorf("serverclient: search snapshots: %w", err))
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, c.statusError("search snapshots", "", resp)
	}
	var body struct {
		Snapshots []catalog.SnapshotSummary `json:"snapshots"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&body); err != nil {
		return nil, c.redactError(fmt.Errorf("serverclient: decode snapshots response: %w", err))
	}
	return body.Snapshots, nil
}

// GetSnapshot fetches the full ManifestV1 for id via GET /api/v1/snapshots/{id}.
func (c *Client) GetSnapshot(ctx context.Context, id string) (*cas.ManifestV1, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("serverclient: snapshot id is required")
	}
	req, err := c.newRequest(ctx, http.MethodGet, c.apiURL("/api/v1/snapshots/"+id, "/api/v1/snapshots/"+url.PathEscape(id), nil), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, c.redactError(fmt.Errorf("serverclient: get snapshot %q: %w", id, err))
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w: %s", store.ErrNotFound, id)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, c.statusError("get snapshot", id, resp)
	}
	var m cas.ManifestV1
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&m); err != nil {
		return nil, c.redactError(fmt.Errorf("serverclient: decode snapshot %q: %w", id, err))
	}
	return &m, nil
}

func (c *Client) listEndpoint(ctx context.Context, apiPath, prefix string) ([]store.ObjectInfo, error) {
	var params url.Values
	if prefix != "" {
		params = url.Values{"prefix": {prefix}}
	}
	req, err := c.newRequest(ctx, http.MethodGet, c.apiURL(apiPath, apiPath, params), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, c.redactError(fmt.Errorf("serverclient: list %s: %w", apiPath, err))
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, c.statusError("list", prefix, resp)
	}
	var body struct {
		Objects []store.ObjectInfo `json:"objects"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&body); err != nil {
		return nil, c.redactError(fmt.Errorf("serverclient: decode list response: %w", err))
	}
	return body.Objects, nil
}

func (c *Client) keyURL(key string) (string, error) {
	if err := store.ValidateKey(key); err != nil {
		return "", err
	}
	if c.prefix != "" {
		full := c.prefix + "/" + key
		return c.apiURL("/api/v1/objects/"+full, "/api/v1/objects/"+escapeSlashKey(full), nil), nil
	}
	if key == cas.RepoConfigKey {
		return c.apiURL("/api/v1/repo", "/api/v1/repo", nil), nil
	}
	if sha, ok := parseCASBlobKey(key); ok {
		return c.apiURL("/api/v1/blobs/"+sha, "/api/v1/blobs/"+sha, nil), nil
	}
	if host, id, ok := parseCASManifestKey(key); ok {
		return c.apiURL("/api/v1/manifests/"+host+"/"+id, "/api/v1/manifests/"+url.PathEscape(host)+"/"+url.PathEscape(id), nil), nil
	}
	return c.apiURL("/api/v1/objects/"+key, "/api/v1/objects/"+escapeSlashKey(key), nil), nil
}

func (c *Client) apiURL(unescapedPath, escapedPath string, query url.Values) string {
	u := *c.endpoint
	p := unescapedPath
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	rp := escapedPath
	if !strings.HasPrefix(rp, "/") {
		rp = "/" + rp
	}
	if c.basePath != "" {
		p = c.basePath + p
	}
	if c.rawBasePath != "" {
		rp = c.rawBasePath + rp
	}
	u.Path = p
	u.RawPath = rp
	if len(query) > 0 {
		u.RawQuery = query.Encode()
	}
	return u.String()
}

func (c *Client) newRequest(ctx context.Context, method, rawURL string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, c.redactError(fmt.Errorf("serverclient: build request: %w", err))
	}
	if c.bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearerToken)
	}
	return req, nil
}

func (c *Client) statusError(op, key string, resp *http.Response) error {
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	msg := strings.TrimSpace(string(bytes.TrimSpace(snippet)))
	msg = config.Redact(msg, c.bearerToken)
	if key != "" {
		if msg != "" {
			return fmt.Errorf("serverclient: %s %q: HTTP %d: %s", op, key, resp.StatusCode, msg)
		}
		return fmt.Errorf("serverclient: %s %q: HTTP %d", op, key, resp.StatusCode)
	}
	if msg != "" {
		return fmt.Errorf("serverclient: %s: HTTP %d: %s", op, resp.StatusCode, msg)
	}
	return fmt.Errorf("serverclient: %s: HTTP %d", op, resp.StatusCode)
}

func (c *Client) redactError(err error) error {
	if err == nil || c.bearerToken == "" {
		return err
	}
	msg := config.Redact(err.Error(), c.bearerToken)
	if msg == err.Error() {
		return err
	}
	return errors.New(msg)
}

func canMatchNonReservedObject(prefix string) bool {
	if prefix == "" {
		return true
	}
	if prefix == cas.RepoConfigKey {
		return false
	}
	for _, res := range []string{"locks", "blobs", "manifests"} {
		if prefix == res || strings.HasPrefix(prefix, res+"/") {
			return false
		}
	}
	return true
}

func parseCASBlobKey(key string) (string, bool) {
	if !strings.HasPrefix(key, "blobs/sha256/") {
		return "", false
	}
	parts := strings.Split(key, "/")
	if len(parts) != 5 {
		return "", false
	}
	sha := parts[4]
	if cas.IsValidSHA256Hex(sha) && parts[2] == sha[0:2] && parts[3] == sha[2:4] {
		return sha, true
	}
	return "", false
}

func parseCASManifestKey(key string) (host, id string, ok bool) {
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

func escapeSlashKey(key string) string {
	segs := strings.Split(key, "/")
	for i := range segs {
		segs[i] = url.PathEscape(segs[i])
	}
	return strings.Join(segs, "/")
}

func parseHTTPTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, errors.New("empty timestamp")
	}
	for _, layout := range []string{http.TimeFormat, time.RFC1123, time.RFC1123Z, time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp %q", raw)
}

func drainAndClose(rc io.ReadCloser) {
	if rc == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(rc, 64<<10))
	_ = rc.Close()
}
