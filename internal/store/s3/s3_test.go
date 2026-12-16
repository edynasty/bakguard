package s3store_test

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/store"
	s3store "github.com/edynasty/bakguard/internal/store/s3"
	"github.com/edynasty/bakguard/internal/store/storetest"
)

func TestS3SigV4Vectors(t *testing.T) {
	creds := s3store.Credentials{
		AccessKey: "AKIAIOSFODNN7EXAMPLE",
		SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
	}
	ts := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)

	t.Run("GETObjectRange", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/test.txt", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Range", "bytes=0-9")

		if err := s3store.SignRequest(req, creds, "us-east-1", "s3", ts, s3store.EmptyPayloadSHA256); err != nil {
			t.Fatalf("SignRequest() error = %v", err)
		}
		want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
		if got := req.Header.Get("Authorization"); got != want {
			t.Fatalf("Authorization =\n  %s\nwant\n  %s", got, want)
		}
	})

	t.Run("PUTObjectSpecialCharAndHeaders", func(t *testing.T) {
		payload := []byte("Welcome to Amazon S3.")
		sum := sha256.Sum256(payload)
		payloadHash := hex.EncodeToString(sum[:])

		req, err := http.NewRequest(http.MethodPut, "https://examplebucket.s3.amazonaws.com/test%24file.text", bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Date", "Fri, 24 May 2013 00:00:00 GMT")
		req.Header.Set("x-amz-storage-class", "REDUCED_REDUNDANCY")

		if err := s3store.SignRequest(req, creds, "us-east-1", "s3", ts, payloadHash); err != nil {
			t.Fatalf("SignRequest() error = %v", err)
		}
		want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, SignedHeaders=date;host;x-amz-content-sha256;x-amz-date;x-amz-storage-class, Signature=98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd"
		if got := req.Header.Get("Authorization"); got != want {
			t.Fatalf("Authorization =\n  %s\nwant\n  %s", got, want)
		}
	})

	t.Run("GETBucketListQuery", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/?max-keys=2&prefix=J", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := s3store.SignRequest(req, creds, "us-east-1", "s3", ts, s3store.EmptyPayloadSHA256); err != nil {
			t.Fatalf("SignRequest() error = %v", err)
		}
		want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7"
		if got := req.Header.Get("Authorization"); got != want {
			t.Fatalf("Authorization =\n  %s\nwant\n  %s", got, want)
		}
	})
}

type s3Object struct {
	data    []byte
	modTime time.Time
	etag    string
}

type mockS3Server struct {
	mu       sync.Mutex
	bucket   string
	region   string
	creds    s3store.Credentials
	pageSize int
	objects  map[string]s3Object
}

func newMockS3Server(t *testing.T, bucket, region string, creds s3store.Credentials, pageSize int) (*httptest.Server, *mockS3Server) {
	t.Helper()
	m := &mockS3Server{
		bucket:   bucket,
		region:   region,
		creds:    creds,
		pageSize: pageSize,
		objects:  make(map[string]s3Object),
	}
	srv := httptest.NewServer(http.HandlerFunc(m.serveHTTP))
	t.Cleanup(srv.Close)
	return srv, m
}

func (m *mockS3Server) verifySigV4(r *http.Request) error {
	auth := r.Header.Get("Authorization")
	if auth == "" {
		return fmt.Errorf("missing Authorization header")
	}
	const prefix = "AWS4-HMAC-SHA256 "
	if !strings.HasPrefix(auth, prefix) {
		return fmt.Errorf("unexpected auth scheme %q", auth)
	}
	var signedHeadersList []string
	for _, part := range strings.Split(strings.TrimPrefix(auth, prefix), ",") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "SignedHeaders=") {
			signedHeadersList = strings.Split(strings.TrimPrefix(part, "SignedHeaders="), ";")
			break
		}
	}
	if len(signedHeadersList) == 0 {
		return fmt.Errorf("missing SignedHeaders in %q", auth)
	}
	hasHost, hasDate, hasSHA := false, false, false
	for _, h := range signedHeadersList {
		switch h {
		case "host":
			hasHost = true
		case "x-amz-date":
			hasDate = true
		case "x-amz-content-sha256":
			hasSHA = true
		}
	}
	if !hasHost || !hasDate || !hasSHA {
		return fmt.Errorf("SignedHeaders %v missing required S3 headers", signedHeadersList)
	}

	amzDate := r.Header.Get("X-Amz-Date")
	ts, err := time.Parse("20060102T150405Z", amzDate)
	if err != nil {
		return fmt.Errorf("invalid X-Amz-Date %q: %w", amzDate, err)
	}
	payloadHash := r.Header.Get("X-Amz-Content-Sha256")
	clone := r.Clone(r.Context())
	clone.Host = r.Host
	clone.Header = make(http.Header)
	for _, h := range signedHeadersList {
		if h == "host" {
			continue
		}
		for _, v := range r.Header.Values(h) {
			clone.Header.Add(h, v)
		}
	}
	if err := s3store.SignRequest(clone, m.creds, m.region, "s3", ts, payloadHash); err != nil {
		return err
	}
	if strings.Contains(r.URL.RawQuery, "+") {
		return fmt.Errorf("raw wire query %q uses '+' instead of '%%20'", r.URL.RawQuery)
	}
	if clone.Header.Get("Authorization") != auth {
		return fmt.Errorf("signature mismatch: got %q, want %q", auth, clone.Header.Get("Authorization"))
	}
	return nil
}

func (m *mockS3Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if err := m.verifySigV4(r); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	prefixPath := "/" + m.bucket
	if r.URL.Path == prefixPath && r.URL.Query().Get("list-type") == "2" {
		m.handleListV2(w, r)
		return
	}
	if !strings.HasPrefix(r.URL.Path, prefixPath+"/") {
		http.NotFound(w, r)
		return
	}
	key := strings.TrimPrefix(r.URL.Path, prefixPath+"/")

	m.mu.Lock()
	defer m.mu.Unlock()

	switch r.Method {
	case http.MethodPut:
		_, exists := m.objects[key]
		if r.Header.Get("If-None-Match") == "*" && exists {
			http.Error(w, "<Error><Code>PreconditionFailed</Code></Error>", http.StatusPreconditionFailed)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read body", http.StatusBadRequest)
			return
		}
		sum := md5.Sum(body)
		etag := fmt.Sprintf(`"%s"`, hex.EncodeToString(sum[:]))
		m.objects[key] = s3Object{
			data:    body,
			modTime: time.Now().UTC().Truncate(time.Second),
			etag:    etag,
		}
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusOK)

	case http.MethodGet, http.MethodHead:
		obj, ok := m.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`<Error><Code>NoSuchKey</Code></Error>`))
			}
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(obj.data)))
		w.Header().Set("Last-Modified", obj.modTime.UTC().Format(http.TimeFormat))
		w.Header().Set("ETag", obj.etag)
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(obj.data)
		}

	case http.MethodDelete:
		if _, ok := m.objects[key]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(m.objects, key)
		w.WriteHeader(http.StatusNoContent)

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (m *mockS3Server) handleListV2(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	prefix := q.Get("prefix")
	token := q.Get("continuation-token")
	maxKeys := m.pageSize
	if mk := q.Get("max-keys"); mk != "" {
		if n, err := strconv.Atoi(mk); err == nil && n > 0 && n < maxKeys {
			maxKeys = n
		}
	}
	if maxKeys <= 0 {
		maxKeys = 1000
	}

	m.mu.Lock()
	var keys []string
	for k := range m.objects {
		if prefix == "" || strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	start := 0
	if token != "" {
		if idx, err := strconv.Atoi(token); err == nil && idx >= 0 {
			start = idx
		}
	}
	if start > len(keys) {
		start = len(keys)
	}
	end := start + maxKeys
	isTruncated := false
	nextToken := ""
	if end < len(keys) {
		isTruncated = true
		nextToken = strconv.Itoa(end)
	} else {
		end = len(keys)
	}

	type contentXML struct {
		Key          string `xml:"Key"`
		LastModified string `xml:"LastModified"`
		ETag         string `xml:"ETag"`
		Size         int64  `xml:"Size"`
	}
	type listResultXML struct {
		XMLName               xml.Name     `xml:"ListBucketResult"`
		Name                  string       `xml:"Name"`
		Prefix                string       `xml:"Prefix"`
		KeyCount              int          `xml:"KeyCount"`
		MaxKeys               int          `xml:"MaxKeys"`
		IsTruncated           bool         `xml:"IsTruncated"`
		NextContinuationToken string       `xml:"NextContinuationToken,omitempty"`
		Contents              []contentXML `xml:"Contents"`
	}
	res := listResultXML{
		Name:                  m.bucket,
		Prefix:                prefix,
		KeyCount:              end - start,
		MaxKeys:               maxKeys,
		IsTruncated:           isTruncated,
		NextContinuationToken: nextToken,
	}
	for _, k := range keys[start:end] {
		obj := m.objects[k]
		res.Contents = append(res.Contents, contentXML{
			Key:          k,
			LastModified: obj.modTime.UTC().Format(time.RFC3339),
			ETag:         obj.etag,
			Size:         int64(len(obj.data)),
		})
	}
	m.mu.Unlock()

	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(res)
}

func TestS3SigV4AndContract(t *testing.T) {
	creds := s3store.Credentials{
		AccessKey: "minioadmin",
		SecretKey: "minioadminsecret",
	}
	srv, _ := newMockS3Server(t, "bakguard-bucket", "us-east-1", creds, 2)

	s, err := s3store.New(s3store.Config{
		Name:      "minio",
		Endpoint:  srv.URL,
		Bucket:    "bakguard-bucket",
		Region:    "us-east-1",
		Prefix:    "tenant/backups",
		AccessKey: creds.AccessKey,
		SecretKey: creds.SecretKey,
	})
	if err != nil {
		t.Fatalf("s3store.New() error = %v", err)
	}
	if s.Type() != "s3" {
		t.Fatalf("Type() = %q, want %q", s.Type(), "s3")
	}

	storetest.RunContract(t, s)

	// Verify keys with spaces and SigV4-escaped characters ($/#) round-trip cleanly.
	ctx := context.Background()
	specialKey := "folder with spaces/file #1$2.txt"
	if err := s.Put(ctx, specialKey, bytes.NewReader([]byte("s3-special")), 10); err != nil {
		t.Fatalf("Put(specialKey) error = %v", err)
	}
	rc, err := s.Get(ctx, specialKey)
	if err != nil {
		t.Fatalf("Get(specialKey) error = %v", err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || string(got) != "s3-special" {
		t.Fatalf("Get(specialKey) = %q, %v", got, err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestS3PaginationAndVirtualHostStyle(t *testing.T) {
	creds := s3store.Credentials{
		AccessKey:    "ak",
		SecretKey:    "sk",
		SessionToken: "sess-tok",
	}
	srv, _ := newMockS3Server(t, "bkt", "eu-central-1", creds, 2)

	s, err := s3store.New(s3store.Config{
		Name:         "garage",
		Endpoint:     srv.URL,
		Bucket:       "bkt",
		Region:       "eu-central-1",
		AccessKey:    creds.AccessKey,
		SecretKey:    creds.SecretKey,
		SessionToken: creds.SessionToken,
	})
	if err != nil {
		t.Fatalf("s3store.New() error = %v", err)
	}

	ctx := context.Background()
	for i := 0; i < 7; i++ {
		k := fmt.Sprintf("blobs/item-%02d.dat", i)
		if err := s.Put(ctx, k, bytes.NewReader([]byte(k)), int64(len(k))); err != nil {
			t.Fatalf("Put(%q) error = %v", k, err)
		}
	}

	listed, err := s.List(ctx, "")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(listed) != 7 {
		t.Fatalf("List() len = %d, want 7", len(listed))
	}
	for i, obj := range listed {
		want := fmt.Sprintf("blobs/item-%02d.dat", i)
		if obj.Key != want {
			t.Fatalf("listed[%d].Key = %q, want %q", i, obj.Key, want)
		}
	}

	// Verify virtual-host style URL and Host header generation.
	pathStyle := false
	var capturedHost, capturedPath string
	vhostStore, err := s3store.New(s3store.Config{
		Name:      "aws-s3",
		Endpoint:  "https://s3.us-west-2.amazonaws.com",
		Bucket:    "my-backups",
		Region:    "us-west-2",
		Prefix:    "prod",
		AccessKey: "ak",
		SecretKey: "sk",
		PathStyle: &pathStyle,
		HTTPClient: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				capturedHost = r.URL.Host
				capturedPath = r.URL.Path
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader("")),
					Header:     make(http.Header),
				}, nil
			}),
		},
	})
	if err != nil {
		t.Fatalf("s3store.New(vhost) error = %v", err)
	}
	if err := vhostStore.Put(ctx, "repo.json", bytes.NewReader([]byte("{}")), 2); err != nil {
		t.Fatalf("vhost Put() error = %v", err)
	}
	if capturedHost != "my-backups.s3.us-west-2.amazonaws.com" {
		t.Fatalf("vhost Host = %q, want %q", capturedHost, "my-backups.s3.us-west-2.amazonaws.com")
	}
	if capturedPath != "/prod/repo.json" {
		t.Fatalf("vhost Path = %q, want %q", capturedPath, "/prod/repo.json")
	}
	if _, ok := any(vhostStore).(store.AtomicLocker); !ok {
		t.Fatal("s3store.Store must implement store.AtomicLocker")
	}
}

func TestS3ListSpacesQueryAndRedactedEndpoint(t *testing.T) {
	creds := s3store.Credentials{
		AccessKey: "ak",
		SecretKey: "sk",
	}
	srv, _ := newMockS3Server(t, "space-bkt", "us-east-1", creds, 10)

	// Verify spaces in Prefix and List prefix encode as %20 on the wire (never '+').
	s, err := s3store.New(s3store.Config{
		Name:      "space-s3",
		Endpoint:  srv.URL,
		Bucket:    "space-bkt",
		Region:    "us-east-1",
		Prefix:    "my folder",
		AccessKey: creds.AccessKey,
		SecretKey: creds.SecretKey,
	})
	if err != nil {
		t.Fatalf("s3store.New() error = %v", err)
	}
	ctx := context.Background()
	if err := s.Put(ctx, "sub folder/file 1.txt", bytes.NewReader([]byte("ok")), 2); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	objs, err := s.List(ctx, "sub folder/")
	if err != nil {
		t.Fatalf("List() with space prefix error = %v", err)
	}
	if len(objs) != 1 || objs[0].Key != "sub folder/file 1.txt" {
		t.Fatalf("List() = %+v, want [sub folder/file 1.txt]", objs)
	}

	// Verify embedded Endpoint credentials are stripped and never leak in requests or errors.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.User != nil {
			http.Error(w, "userinfo leaked in request", http.StatusInternalServerError)
			return
		}
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer errSrv.Close()

	secretEndpoint := strings.Replace(errSrv.URL, "http://", "http://alice:s3-endpoint-secret@", 1)
	redactedStore, err := s3store.New(s3store.Config{
		Name:      "redacted-s3",
		Endpoint:  secretEndpoint,
		Bucket:    "bkt",
		AccessKey: "ak",
		SecretKey: "sk",
	})
	if err != nil {
		t.Fatalf("s3store.New(secretEndpoint) error = %v", err)
	}
	pingErr := redactedStore.Ping(ctx)
	if pingErr == nil {
		t.Fatal("Ping() = nil, want HTTP 500 error")
	}
	if strings.Contains(pingErr.Error(), "s3-endpoint-secret") {
		t.Fatalf("Ping() error leaked endpoint password: %v", pingErr)
	}
}
