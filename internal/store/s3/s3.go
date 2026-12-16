package s3store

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
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/store"
)

const (
	defaultRegion      = "us-east-1"
	defaultHTTPTimeout = 60 * time.Second
)

// Config configures an S3-compatible store.Store and store.AtomicLocker.
type Config struct {
	Name         string
	Endpoint     string
	Bucket       string
	Region       string
	Prefix       string
	AccessKey    string
	SecretKey    string
	SessionToken string
	PathStyle    *bool
	HTTPClient   *http.Client
	Now          func() time.Time
}

// Store implements store.Store and store.AtomicLocker against S3-compatible APIs.
type Store struct {
	name      string
	endpoint  *url.URL
	basePath  string
	bucket    string
	region    string
	prefix    string
	creds     Credentials
	pathStyle bool
	client    *http.Client
	now       func() time.Time
}

// New validates cfg and constructs an S3 Store.
func New(cfg Config) (*Store, error) {
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		return nil, fmt.Errorf("s3 store: name is required")
	}
	bucket := strings.TrimSpace(cfg.Bucket)
	if bucket == "" {
		return nil, fmt.Errorf("s3 store: bucket is required")
	}
	if cfg.AccessKey == "" || cfg.SecretKey == "" {
		return nil, fmt.Errorf("s3 store: access key and secret key are required")
	}

	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = defaultRegion
	}

	rawEndpoint := strings.TrimSpace(cfg.Endpoint)
	if rawEndpoint == "" {
		rawEndpoint = fmt.Sprintf("https://s3.%s.amazonaws.com", region)
	}
	u, err := url.Parse(rawEndpoint)
	if err != nil {
		return nil, fmt.Errorf("s3 store: parse endpoint: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("s3 store: endpoint %q must be an http(s) URL with host", u.Redacted())
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""

	prefix := strings.Trim(strings.TrimSpace(cfg.Prefix), "/")
	if prefix != "" {
		if err := store.ValidatePrefix(prefix); err != nil {
			return nil, fmt.Errorf("s3 store: invalid prefix: %w", err)
		}
	}

	pathStyle := true
	if cfg.PathStyle != nil {
		pathStyle = *cfg.PathStyle
	}

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout}
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &Store{
		name:     name,
		endpoint: u,
		basePath: strings.TrimSuffix(u.Path, "/"),
		bucket:   bucket,
		region:   region,
		prefix:   prefix,
		creds: Credentials{
			AccessKey:    cfg.AccessKey,
			SecretKey:    cfg.SecretKey,
			SessionToken: cfg.SessionToken,
		},
		pathStyle: pathStyle,
		client:    client,
		now:       nowFn,
	}, nil
}

// Name returns the configured store name.
func (s *Store) Name() string {
	return s.name
}

// Type returns "s3".
func (s *Store) Type() string {
	return "s3"
}

// Put uploads r to key using SigV4 signing.
func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	return s.put(ctx, key, r, size, false)
}

// PutIfAbsent uploads r to key only if it does not already exist (If-None-Match: *).
func (s *Store) PutIfAbsent(ctx context.Context, key string, r io.Reader, size int64) error {
	return s.put(ctx, key, r, size, true)
}

func (s *Store) put(ctx context.Context, key string, r io.Reader, size int64, ifNoneMatch bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("s3 store: nil reader for key %q", key)
	}
	if err := store.ValidateKey(key); err != nil {
		return err
	}

	body := r
	payloadHash := UnsignedPayload
	if size == 0 {
		body = http.NoBody
		payloadHash = EmptyPayloadSHA256
	}

	req, err := s.newSignedRequest(ctx, http.MethodPut, s.objectURL(key, nil), body, payloadHash, func(req *http.Request) {
		if size >= 0 {
			req.ContentLength = size
		}
		if ifNoneMatch {
			req.Header.Set("If-None-Match", "*")
		}
	})
	if err != nil {
		return err
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("s3 store: put %q: %w", key, err)
	}
	defer drainAndClose(resp.Body)

	if ifNoneMatch && (resp.StatusCode == http.StatusPreconditionFailed || isConflictAlreadyExists(resp)) {
		return fmt.Errorf("%w: %s", store.ErrAlreadyExists, key)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return statusError("put", key, resp)
	}
	return nil
}

// Get downloads key, returning store.ErrNotFound if it does not exist.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidateKey(key); err != nil {
		return nil, err
	}

	req, err := s.newSignedRequest(ctx, http.MethodGet, s.objectURL(key, nil), nil, EmptyPayloadSHA256, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("s3 store: get %q: %w", key, err)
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

// Stat retrieves object metadata for key via HEAD, returning store.ErrNotFound if missing.
func (s *Store) Stat(ctx context.Context, key string) (store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return store.ObjectInfo{}, err
	}
	if err := store.ValidateKey(key); err != nil {
		return store.ObjectInfo{}, err
	}

	req, err := s.newSignedRequest(ctx, http.MethodHead, s.objectURL(key, nil), nil, EmptyPayloadSHA256, nil)
	if err != nil {
		return store.ObjectInfo{}, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return store.ObjectInfo{}, fmt.Errorf("s3 store: stat %q: %w", key, err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusNotFound {
		return store.ObjectInfo{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return store.ObjectInfo{}, statusError("stat", key, resp)
	}

	modTime, err := parseS3Time(resp.Header.Get("Last-Modified"))
	if err != nil {
		modTime = time.Now().UTC()
	}
	return store.ObjectInfo{
		Key:     key,
		Size:    max(0, resp.ContentLength),
		ModTime: modTime,
		ETag:    strings.Trim(resp.Header.Get("ETag"), `"`),
	}, nil
}

type listBucketResultXML struct {
	IsTruncated           bool              `xml:"IsTruncated"`
	NextContinuationToken string            `xml:"NextContinuationToken"`
	Contents              []listContentsXML `xml:"Contents"`
}

type listContentsXML struct {
	Key          string `xml:"Key"`
	LastModified string `xml:"LastModified"`
	ETag         string `xml:"ETag"`
	Size         int64  `xml:"Size"`
}

// List enumerates objects matching prefix using S3 ListObjectsV2 pagination.
func (s *Store) List(ctx context.Context, prefix string) ([]store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidatePrefix(prefix); err != nil {
		return nil, err
	}

	fullPrefix := s.fullPrefix(prefix)
	var token string
	var out []store.ObjectInfo

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		q := url.Values{}
		q.Set("list-type", "2")
		if fullPrefix != "" {
			q.Set("prefix", fullPrefix)
		}
		if token != "" {
			q.Set("continuation-token", token)
		}

		req, err := s.newSignedRequest(ctx, http.MethodGet, s.bucketURL(q), nil, EmptyPayloadSHA256, nil)
		if err != nil {
			return nil, err
		}
		resp, err := s.client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("s3 store: list %q: %w", prefix, err)
		}

		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		drainAndClose(resp.Body)
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			if readErr == nil && len(raw) > 0 {
				return nil, fmt.Errorf("s3 store: list %q: HTTP %d: %s", prefix, resp.StatusCode, strings.TrimSpace(string(raw)))
			}
			return nil, fmt.Errorf("s3 store: list %q: HTTP %d", prefix, resp.StatusCode)
		}
		if readErr != nil {
			return nil, fmt.Errorf("s3 store: read list response: %w", readErr)
		}

		var res listBucketResultXML
		if err := xml.Unmarshal(raw, &res); err != nil {
			return nil, fmt.Errorf("s3 store: parse list xml: %w", err)
		}

		for _, obj := range res.Contents {
			relKey := s.stripPrefix(obj.Key)
			if relKey == "" || strings.HasSuffix(relKey, "/") {
				continue
			}
			if prefix != "" && !strings.HasPrefix(relKey, prefix) {
				continue
			}
			modTime, _ := parseS3Time(obj.LastModified)
			out = append(out, store.ObjectInfo{
				Key:     relKey,
				Size:    obj.Size,
				ModTime: modTime,
				ETag:    strings.Trim(obj.ETag, `"`),
			})
		}

		if !res.IsTruncated || res.NextContinuationToken == "" || res.NextContinuationToken == token {
			break
		}
		token = res.NextContinuationToken
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].Key < out[j].Key
	})
	return out, nil
}

// Delete removes key, mapping HTTP 404 to store.ErrNotFound.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := store.ValidateKey(key); err != nil {
		return err
	}

	req, err := s.newSignedRequest(ctx, http.MethodDelete, s.objectURL(key, nil), nil, EmptyPayloadSHA256, nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("s3 store: delete %q: %w", key, err)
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

// Ping verifies S3 bucket access and credentials via ListObjectsV2 (max-keys=1).
func (s *Store) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	q := url.Values{}
	q.Set("list-type", "2")
	q.Set("max-keys", "1")
	if s.prefix != "" {
		q.Set("prefix", s.prefix+"/")
	}

	req, err := s.newSignedRequest(ctx, http.MethodGet, s.bucketURL(q), nil, EmptyPayloadSHA256, nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("s3 store: ping: %w", err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return statusError("ping", "", resp)
	}
	return nil
}

func (s *Store) newSignedRequest(
	ctx context.Context,
	method string,
	target *url.URL,
	body io.Reader,
	payloadHash string,
	prepare func(*http.Request),
) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, fmt.Errorf("s3 store: build request: %w", err)
	}
	req.Host = target.Host
	if prepare != nil {
		prepare(req)
	}
	if err := SignRequest(req, s.creds, s.region, "s3", s.now(), payloadHash); err != nil {
		return nil, err
	}
	return req, nil
}

func (s *Store) bucketURL(q url.Values) *url.URL {
	u := *s.endpoint
	if s.pathStyle {
		u.Path = joinURLPath(s.basePath, s.bucket)
	} else {
		u.Host = s.bucket + "." + s.endpoint.Host
		if s.basePath == "" {
			u.Path = "/"
		} else {
			u.Path = s.basePath
		}
	}
	u.RawQuery = encodeS3Query(q)
	return &u
}

func (s *Store) objectURL(key string, q url.Values) *url.URL {
	fullKey := s.fullKey(key)
	u := *s.endpoint
	if s.pathStyle {
		u.Path = joinURLPath(s.basePath, path.Join(s.bucket, fullKey))
	} else {
		u.Host = s.bucket + "." + s.endpoint.Host
		u.Path = joinURLPath(s.basePath, fullKey)
	}
	u.RawQuery = encodeS3Query(q)
	return &u
}

func encodeS3Query(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	return strings.ReplaceAll(q.Encode(), "+", "%20")
}

func (s *Store) fullKey(key string) string {
	if s.prefix == "" {
		return key
	}
	return s.prefix + "/" + key
}

func (s *Store) fullPrefix(prefix string) string {
	if s.prefix == "" {
		return prefix
	}
	if prefix == "" {
		return s.prefix + "/"
	}
	return s.prefix + "/" + prefix
}

func (s *Store) stripPrefix(fullKey string) string {
	if s.prefix == "" {
		return fullKey
	}
	return strings.TrimPrefix(fullKey, s.prefix+"/")
}

func joinURLPath(base, rel string) string {
	base = strings.TrimSuffix(base, "/")
	rel = strings.TrimPrefix(rel, "/")
	if base == "" {
		return "/" + rel
	}
	if rel == "" {
		return base
	}
	return base + "/" + rel
}

func isConflictAlreadyExists(resp *http.Response) bool {
	if resp.StatusCode != http.StatusConflict {
		return false
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return bytes.Contains(body, []byte("ConditionalRequestConflict")) ||
		bytes.Contains(body, []byte("PreconditionFailed"))
}

func parseS3Time(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, fmt.Errorf("empty timestamp")
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		http.TimeFormat,
		time.RFC1123,
		time.RFC1123Z,
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp %q", raw)
}

func statusError(op, key string, resp *http.Response) error {
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	msg := strings.TrimSpace(string(bytes.TrimSpace(snippet)))
	if key != "" {
		if msg != "" {
			return fmt.Errorf("s3 store: %s %q: HTTP %d: %s", op, key, resp.StatusCode, msg)
		}
		return fmt.Errorf("s3 store: %s %q: HTTP %d", op, key, resp.StatusCode)
	}
	if msg != "" {
		return fmt.Errorf("s3 store: %s: HTTP %d: %s", op, resp.StatusCode, msg)
	}
	return fmt.Errorf("s3 store: %s: HTTP %d", op, resp.StatusCode)
}

func drainAndClose(rc io.ReadCloser) {
	if rc == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(rc, 64<<10))
	_ = rc.Close()
}
