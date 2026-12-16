package server_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/crypto"
	"github.com/edynasty/bakguard/internal/server"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/store/local"
)

func makePlainBKG1(t *testing.T, plaintext []byte) (encoded []byte, shaHex string) {
	t.Helper()
	var buf bytes.Buffer
	stats, err := crypto.EncodeStream(&buf, bytes.NewReader(plaintext), crypto.EncodeOptions{
		Compress: true,
		Encrypt:  false,
	})
	if err != nil {
		t.Fatalf("EncodeStream plain: %v", err)
	}
	return buf.Bytes(), stats.PlainSHA256
}

func makeEncryptedBKG1(t *testing.T, plaintext []byte, dek []byte, objectKey string) (encoded []byte, shaHex string) {
	t.Helper()
	var buf bytes.Buffer
	stats, err := crypto.EncodeStream(&buf, bytes.NewReader(plaintext), crypto.EncodeOptions{
		Compress:  true,
		Encrypt:   true,
		DEK:       dek,
		ObjectKey: objectKey,
	})
	if err != nil {
		t.Fatalf("EncodeStream encrypted: %v", err)
	}
	return buf.Bytes(), stats.PlainSHA256
}

func doJSONReq(t *testing.T, client *http.Client, method, url, token string, body []byte, contentType string) (*http.Response, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatalf("NewRequest(%s %s): %v", method, url, err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do(%s %s): %v", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("ReadAll(%s %s): %v", method, url, err)
	}
	return resp, raw
}

func TestServerAuthScopesAndHostPrefix(t *testing.T) {
	readTok, readHash, err := server.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken(read): %v", err)
	}
	writeTok, writeHash, err := server.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken(write): %v", err)
	}
	adminTok, adminHash, err := server.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken(admin): %v", err)
	}
	hostATok, hostAHash, err := server.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken(hostA): %v", err)
	}
	if !strings.HasPrefix(readTok, "bkg_") || readHash != server.HashToken(readTok) {
		t.Fatalf("unexpected token/hash format: %q / %q", readTok, readHash)
	}

	dataDir := t.TempDir()
	srv, err := server.New(server.Config{
		DataDir:       dataDir,
		GCGraceWindow: -1,
		Tokens: []server.TokenRule{
			{Name: "reader", TokenHash: readHash, Scopes: []string{"read"}},
			{Name: "writer", TokenHash: writeHash, Scopes: []string{"read", "write"}},
			{Name: "admin", TokenHash: adminHash, Scopes: []string{"admin"}},
			{Name: "host-a-agent", TokenHash: hostAHash, Scopes: []string{"read", "write"}, HostPrefix: "host-a"},
		},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	defer func() { _ = srv.Close() }()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	hc := ts.Client()

	// Public health works without token.
	resp, raw := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/health", "", nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /health status = %d, want 200 (%s)", resp.StatusCode, raw)
	}

	// Unauthenticated requests to protected routes fail with 401.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/stats"},
		{http.MethodGet, "/api/v1/snapshots"},
		{http.MethodPost, "/api/v1/gc"},
	} {
		resp, _ := doJSONReq(t, hc, tc.method, ts.URL+tc.path, "", nil, "")
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s %s without token status = %d, want 401", tc.method, tc.path, resp.StatusCode)
		}
		respBad, _ := doJSONReq(t, hc, tc.method, ts.URL+tc.path, "bkg_wrong_token", nil, "")
		if respBad.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s %s bad token status = %d, want 401", tc.method, tc.path, respBad.StatusCode)
		}
	}

	// Invalid blob sha256 rejected with 400.
	for _, badSHA := range []string{
		"not-a-hash",
		strings.Repeat("A", 64), // uppercase invalid
		strings.Repeat("a", 63),
	} {
		resp, _ := doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/blobs/"+badSHA, writeTok, []byte("x"), "application/octet-stream")
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("PUT /blobs/%s status = %d, want 400", badSHA, resp.StatusCode)
		}
		respGet, _ := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/blobs/"+badSHA, readTok, nil, "")
		if respGet.StatusCode != http.StatusBadRequest {
			t.Fatalf("GET /blobs/%s status = %d, want 400", badSHA, respGet.StatusCode)
		}
	}

	// Prepare valid blob and manifests.
	blobBytes, blobSHA := makePlainBKG1(t, []byte("hello auth scope test"))
	snapA := cas.ManifestV1{
		SchemaVersion:  1,
		SnapshotID:     "01K5X8M4R9A2B3C4D5E6F7G8AA",
		CreatedAt:      time.Now().UTC().Add(-2 * time.Minute),
		HostID:         "host-a-mac",
		Hostname:       "mac.local",
		OS:             "darwin",
		SourcePath:     "/work/a/.env",
		SourceType:     "file",
		ProjectName:    "proj-a",
		RetentionClass: cas.RetentionWorking,
		ContentHash:    "sha256:" + blobSHA,
		TotalSize:      21,
		FileCount:      1,
		Entries: []cas.Entry{{
			RelPath: ".env",
			Mode:    0o600,
			ModTime: time.Now().UTC(),
			Size:    21,
			SHA256:  blobSHA,
		}},
	}
	snapB := snapA
	snapB.SnapshotID = "01K5X8M4R9A2B3C4D5E6F7G8BB"
	snapB.HostID = "host-b-linux"
	snapB.SourcePath = "/work/b/cfg.yaml"
	snapB.ProjectName = "proj-b"

	snapABytes, _ := json.Marshal(snapA)
	snapBBytes, _ := json.Marshal(snapB)

	// Read-only token rejected on PUT/POST/DELETE with 403.
	resp, _ = doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/blobs/"+blobSHA, readTok, blobBytes, "application/octet-stream")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("read token PUT /blobs status = %d, want 403", resp.StatusCode)
	}
	resp, _ = doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/snapshots", readTok, snapABytes, "application/json")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("read token POST /snapshots status = %d, want 403", resp.StatusCode)
	}
	resp, _ = doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/gc", readTok, nil, "")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("read token POST /gc status = %d, want 403", resp.StatusCode)
	}

	// Write token can upload blobs & snapshots, but is rejected on /gc and /admin/reindex (403).
	resp, raw = doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/blobs/"+blobSHA, writeTok, blobBytes, "application/octet-stream")
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		t.Fatalf("write token PUT /blobs status = %d (%s)", resp.StatusCode, raw)
	}
	resp, raw = doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/snapshots", writeTok, snapBBytes, "application/json")
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		t.Fatalf("write token POST /snapshots status = %d (%s)", resp.StatusCode, raw)
	}
	resp, _ = doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/gc", writeTok, nil, "")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("write token POST /gc status = %d, want 403", resp.StatusCode)
	}
	resp, _ = doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/admin/reindex", writeTok, nil, "")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("write token POST /admin/reindex status = %d, want 403", resp.StatusCode)
	}

	// host_prefix isolates snapshots on POST, PUT manifest, GET list, GET by id, DELETE.
	resp, raw = doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/snapshots", hostATok, snapABytes, "application/json")
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		t.Fatalf("host-a token POST own snapshot status = %d (%s)", resp.StatusCode, raw)
	}
	resp, _ = doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/snapshots", hostATok, snapBBytes, "application/json")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("host-a token POST host-b snapshot status = %d, want 403", resp.StatusCode)
	}
	resp, _ = doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/manifests/host-b-linux/"+snapB.SnapshotID, hostATok, snapBBytes, "application/json")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("host-a token PUT host-b manifest status = %d, want 403", resp.StatusCode)
	}
	resp, raw = doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/snapshots", hostATok, nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("host-a token GET /snapshots status = %d (%s)", resp.StatusCode, raw)
	}
	var listResp struct {
		Snapshots []catalog.SnapshotSummary `json:"snapshots"`
	}
	if err := json.Unmarshal(raw, &listResp); err != nil {
		t.Fatalf("decode snapshots list: %v", err)
	}
	if len(listResp.Snapshots) != 1 || listResp.Snapshots[0].SnapshotID != snapA.SnapshotID {
		t.Fatalf("host-a token got snapshots %+v, want only %s", listResp.Snapshots, snapA.SnapshotID)
	}
	resp, _ = doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/snapshots/"+snapB.SnapshotID, hostATok, nil, "")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("host-a token GET host-b snapshot status = %d, want 403", resp.StatusCode)
	}
	resp, _ = doJSONReq(t, hc, http.MethodDelete, ts.URL+"/api/v1/snapshots/"+snapB.SnapshotID, hostATok, nil, "")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("host-a token DELETE host-b snapshot status = %d, want 403", resp.StatusCode)
	}

	// Admin token succeeds on /admin/reindex and /gc.
	resp, raw = doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/admin/reindex", adminTok, nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin POST /admin/reindex status = %d (%s)", resp.StatusCode, raw)
	}
	var reindexRes struct {
		Reindexed int `json:"reindexed"`
	}
	if err := json.Unmarshal(raw, &reindexRes); err != nil || reindexRes.Reindexed != 2 {
		t.Fatalf("unexpected reindex result: %s (err=%v)", raw, err)
	}
	resp, raw = doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/gc?dry_run=true", adminTok, nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin POST /gc status = %d (%s)", resp.StatusCode, raw)
	}
}

func TestServerMode2BlobVerifyAndAtRestEncrypt(t *testing.T) {
	dek, _, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK: %v", err)
	}
	atRestKeyPath := filepath.Join(t.TempDir(), "at-rest.key")
	if err := crypto.SaveKeyFile(atRestKeyPath, dek); err != nil {
		t.Fatalf("SaveKeyFile: %v", err)
	}

	writeTok, writeHash, err := server.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	dataDir := t.TempDir()
	const maxSize int64 = 16 * 1024 // 16 KiB to test decompression bomb limit quickly
	srv, err := server.New(server.Config{
		DataDir:       dataDir,
		MaxFileSize:   maxSize,
		AtRestKeyFile: atRestKeyPath,
		Tokens: []server.TokenRule{
			{Name: "writer", TokenHash: writeHash, Scopes: []string{"read", "write"}},
		},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	defer func() { _ = srv.Close() }()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	hc := ts.Client()

	// Mode 2 GET /api/v1/repo must advertise wire mode "none" even when at_rest_keyfile is active.
	resp, raw := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/repo", writeTok, nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /repo status = %d (%s)", resp.StatusCode, raw)
	}
	var repoCfg cas.RepoConfig
	if err := json.Unmarshal(raw, &repoCfg); err != nil {
		t.Fatalf("unmarshal repo.json: %v", err)
	}
	if repoCfg.Encryption.Mode != cas.EncryptionModeNone {
		t.Fatalf("GET /repo encryption.mode = %q, want %q", repoCfg.Encryption.Mode, cas.EncryptionModeNone)
	}

	// Valid Mode 2 upload.
	plaintext := []byte("secret configuration payload for mode 2 at-rest encryption test")
	wireBKG1, wantSHA := makePlainBKG1(t, plaintext)

	resp, raw = doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/blobs/"+wantSHA, writeTok, wireBKG1, "application/octet-stream")
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		t.Fatalf("PUT valid blob status = %d (%s)", resp.StatusCode, raw)
	}

	// Verify blob on disk IS encrypted with atRestKey (cannot decode without DEK, decodes with DEK).
	blobKey, err := cas.BlobKey(wantSHA)
	if err != nil {
		t.Fatalf("BlobKey: %v", err)
	}
	diskBytes, err := os.ReadFile(filepath.Join(dataDir, filepath.FromSlash(blobKey)))
	if err != nil {
		t.Fatalf("ReadFile on-disk blob: %v", err)
	}
	if _, err := crypto.DecodeStream(io.Discard, bytes.NewReader(diskBytes), crypto.DecodeOptions{}); err == nil {
		t.Fatal("expected on-disk blob to be encrypted at rest, but unencrypted DecodeStream succeeded")
	}
	var diskPlain bytes.Buffer
	diskStats, err := crypto.DecodeStream(&diskPlain, bytes.NewReader(diskBytes), crypto.DecodeOptions{
		DEK:       dek,
		ObjectKey: blobKey,
	})
	if err != nil {
		t.Fatalf("DecodeStream on-disk blob with atRestDEK: %v", err)
	}
	if diskStats.PlainSHA256 != wantSHA || !bytes.Equal(diskPlain.Bytes(), plaintext) {
		t.Fatalf("on-disk decrypted mismatch: got %q (%s), want %q (%s)", diskPlain.Bytes(), diskStats.PlainSHA256, plaintext, wantSHA)
	}

	// GET /api/v1/blobs/{sha256} returns valid unencrypted zstd BKG1 envelope for Mode 2 clients.
	respGet, getWire := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/blobs/"+wantSHA, writeTok, nil, "")
	if respGet.StatusCode != http.StatusOK {
		t.Fatalf("GET blob status = %d (%s)", respGet.StatusCode, getWire)
	}
	var clientPlain bytes.Buffer
	clientStats, err := crypto.DecodeStream(&clientPlain, bytes.NewReader(getWire), crypto.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeStream GET wire response: %v", err)
	}
	if clientStats.PlainSHA256 != wantSHA || !bytes.Equal(clientPlain.Bytes(), plaintext) {
		t.Fatalf("GET wire payload mismatch: got %q, want %q", clientPlain.Bytes(), plaintext)
	}

	// SHA-256 mismatch rejected with 400 and NOT stored.
	wrongPlain := []byte("tampered content")
	wrongWire, wrongSHA := makePlainBKG1(t, wrongPlain)
	fakeTargetSHA := strings.Repeat("0", 64)
	respBad, _ := doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/blobs/"+fakeTargetSHA, writeTok, wrongWire, "application/octet-stream")
	if respBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("PUT mismatched sha256 status = %d, want 400 (wrongSHA=%s)", respBad.StatusCode, wrongSHA)
	}
	fakeKey, _ := cas.BlobKey(fakeTargetSHA)
	if _, statErr := os.Stat(filepath.Join(dataDir, filepath.FromSlash(fakeKey))); !os.IsNotExist(statErr) {
		t.Fatalf("mismatched blob must not be written to disk, stat err = %v", statErr)
	}

	// Encrypted BKG1 upload rejected on Mode 2 endpoint with 400.
	encWire, encSHA := makeEncryptedBKG1(t, plaintext, dek, blobKey)
	respEnc, _ := doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/blobs/"+encSHA, writeTok, encWire, "application/octet-stream")
	if respEnc.StatusCode != http.StatusBadRequest {
		t.Fatalf("PUT encrypted BKG1 on Mode 2 status = %d, want 400", respEnc.StatusCode)
	}

	// Zstd decompression bomb exceeding MaxFileSize rejected with 413/400 and NOT stored.
	bombPlain := bytes.Repeat([]byte("A"), int(maxSize*4))
	bombWire, bombSHA := makePlainBKG1(t, bombPlain)
	if int64(len(bombWire)) >= maxSize {
		t.Fatalf("test setup error: compressed bomb %d >= maxSize %d", len(bombWire), maxSize)
	}
	respBomb, _ := doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/blobs/"+bombSHA, writeTok, bombWire, "application/octet-stream")
	if respBomb.StatusCode != http.StatusRequestEntityTooLarge && respBomb.StatusCode != http.StatusBadRequest {
		t.Fatalf("PUT zstd decompression bomb status = %d, want 413 or 400", respBomb.StatusCode)
	}
	bombKey, _ := cas.BlobKey(bombSHA)
	if _, statErr := os.Stat(filepath.Join(dataDir, filepath.FromSlash(bombKey))); !os.IsNotExist(statErr) {
		t.Fatalf("decompression bomb blob must not be written to disk, stat err = %v", statErr)
	}
}

func TestServerZeroMigrationPlainAndEncryptedModes(t *testing.T) {
	ctx := context.Background()
	adminTok, adminHash, err := server.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	// (a) Unencrypted existing AIO directory -> zero-migration indexed cleanly.
	t.Run("UnencryptedExistingAIODir", func(t *testing.T) {
		aioDir := t.TempDir()
		srcDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(srcDir, "app.conf"), []byte("port=8080\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		aioStore, err := local.New("aio", "local", aioDir)
		if err != nil {
			t.Fatal(err)
		}
		repo, err := cas.InitRepo(ctx, aioStore, cas.InitOptions{Encrypt: false})
		if err != nil {
			t.Fatal(err)
		}
		eng := &snapshot.Engine{Repo: repo, HostID: "workstation-1"}
		saved, err := eng.Save(ctx, snapshot.SaveOptions{
			Path:   filepath.Join(srcDir, "app.conf"),
			Reason: "pre-existing plain AIO snapshot",
		})
		if err != nil {
			t.Fatal(err)
		}

		srv, err := server.New(server.Config{
			DataDir: aioDir,
			Tokens:  []server.TokenRule{{Name: "admin", TokenHash: adminHash, Scopes: []string{"admin"}}},
		})
		if err != nil {
			t.Fatalf("server.New(plain AIO): %v", err)
		}
		defer func() { _ = srv.Close() }()

		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()
		hc := ts.Client()

		resp, raw := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/health", "", nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("health status = %d (%s)", resp.StatusCode, raw)
		}
		var health struct {
			Status  string `json:"status"`
			Indexed bool   `json:"indexed"`
			Mode    string `json:"mode"`
		}
		if err := json.Unmarshal(raw, &health); err != nil || !health.Indexed || health.Status != "ok" {
			t.Fatalf("unexpected health: %s (err=%v)", raw, err)
		}

		resp, raw = doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/snapshots?q=app.conf", adminTok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /snapshots status = %d (%s)", resp.StatusCode, raw)
		}
		var listResp struct {
			Snapshots []catalog.SnapshotSummary `json:"snapshots"`
		}
		if err := json.Unmarshal(raw, &listResp); err != nil {
			t.Fatal(err)
		}
		if len(listResp.Snapshots) != 1 || listResp.Snapshots[0].SnapshotID != saved.SnapshotID {
			t.Fatalf("got snapshots %+v, want %s", listResp.Snapshots, saved.SnapshotID)
		}
	})

	// (b) & (c) E2E encrypted existing AIO directory.
	encDir := t.TempDir()
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, ".env"), []byte("API_KEY=secret123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "second.yaml"), []byte("mode: prod\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	dek, _, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatal(err)
	}
	encStore, err := local.New("aio-enc", "local", encDir)
	if err != nil {
		t.Fatal(err)
	}
	encRepo, err := cas.InitRepo(ctx, encStore, cas.InitOptions{Encrypt: true, DEK: dek})
	if err != nil {
		t.Fatal(err)
	}
	eng := &snapshot.Engine{Repo: encRepo, HostID: "mac-e2e"}
	snap1, err := eng.Save(ctx, snapshot.SaveOptions{
		Path:   filepath.Join(srcDir, ".env"),
		Reason: "e2e secret backup",
	})
	if err != nil {
		t.Fatal(err)
	}

	// (b) Without repo_keyfile -> opaque relay mode (indexed:false, serves repo/blobs/manifests untouched).
	t.Run("EncryptedWithoutKeyfileOpaqueRelay", func(t *testing.T) {
		srv, err := server.New(server.Config{
			DataDir: encDir,
			Tokens:  []server.TokenRule{{Name: "admin", TokenHash: adminHash, Scopes: []string{"admin"}}},
		})
		if err != nil {
			t.Fatalf("server.New(opaque-relay): %v", err)
		}
		defer func() { _ = srv.Close() }()

		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()
		hc := ts.Client()

		for _, ep := range []string{"/api/v1/health", "/api/v1/stats"} {
			tok := ""
			if ep == "/api/v1/stats" {
				tok = adminTok
			}
			resp, raw := doJSONReq(t, hc, http.MethodGet, ts.URL+ep, tok, nil, "")
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET %s status = %d (%s)", ep, resp.StatusCode, raw)
			}
			var statusBody struct {
				Indexed bool   `json:"indexed"`
				Mode    string `json:"mode"`
			}
			if err := json.Unmarshal(raw, &statusBody); err != nil {
				t.Fatalf("decode %s: %v", ep, err)
			}
			if statusBody.Indexed || statusBody.Mode != "opaque-relay" {
				t.Fatalf("%s = %+v, want indexed:false mode:\"opaque-relay\"", ep, statusBody)
			}
		}

		// Serves repo.json, blobs, and encrypted manifests verbatim without error.
		resp, raw := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/repo", adminTok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /repo status = %d (%s)", resp.StatusCode, raw)
		}
		var gotRepo cas.RepoConfig
		if err := json.Unmarshal(raw, &gotRepo); err != nil || gotRepo.Encryption.Mode != cas.EncryptionModeAES256GCM {
			t.Fatalf("opaque relay /repo = %s (err=%v)", raw, err)
		}

		blobSHA := snap1.Entries[0].SHA256
		blobKey, _ := cas.BlobKey(blobSHA)
		resp, blobWire := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/blobs/"+blobSHA, adminTok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET blob status = %d", resp.StatusCode)
		}
		var plain bytes.Buffer
		if _, err := crypto.DecodeStream(&plain, bytes.NewReader(blobWire), crypto.DecodeOptions{DEK: dek, ObjectKey: blobKey}); err != nil {
			t.Fatalf("client failed to decrypt relayed blob: %v", err)
		}
		if plain.String() != "API_KEY=secret123\n" {
			t.Fatalf("relayed blob plaintext = %q", plain.String())
		}

		resp, manWire := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/manifests/"+snap1.HostID+"/"+snap1.SnapshotID, adminTok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET manifest status = %d", resp.StatusCode)
		}
		manKey, _ := cas.ManifestKey(snap1.HostID, snap1.SnapshotID)
		var manPlain bytes.Buffer
		if _, err := crypto.DecodeStream(&manPlain, bytes.NewReader(manWire), crypto.DecodeOptions{DEK: dek, ObjectKey: manKey}); err != nil {
			t.Fatalf("client failed to decrypt relayed manifest: %v", err)
		}

		// Upload a new encrypted blob + manifest through opaque relay.
		newPlain := []byte("relayed opaque upload")
		newSum := sha256.Sum256(newPlain)
		newSHA := hex.EncodeToString(newSum[:])
		newKey, _ := cas.BlobKey(newSHA)
		newWire, _ := makeEncryptedBKG1(t, newPlain, dek, newKey)
		resp, _ = doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/blobs/"+newSHA, adminTok, newWire, "application/octet-stream")
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			t.Fatalf("PUT opaque blob status = %d", resp.StatusCode)
		}

		// Reindex cleanly returns 409 Conflict in opaque relay mode.
		respReindex, _ := doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/admin/reindex", adminTok, nil, "")
		if respReindex.StatusCode != http.StatusConflict {
			t.Fatalf("POST /admin/reindex in opaque mode status = %d, want 409", respReindex.StatusCode)
		}
	})

	// (c) With repo_keyfile -> decrypts & indexes all manifests including later out-of-band uploads via /admin/reindex.
	t.Run("EncryptedWithRepoKeyfileIndexedAndReindex", func(t *testing.T) {
		keyPath := filepath.Join(t.TempDir(), "repo.key")
		if err := crypto.SaveKeyFile(keyPath, dek); err != nil {
			t.Fatal(err)
		}

		srv, err := server.New(server.Config{
			DataDir:     encDir,
			RepoKeyFile: keyPath,
			Tokens:      []server.TokenRule{{Name: "admin", TokenHash: adminHash, Scopes: []string{"admin"}}},
		})
		if err != nil {
			t.Fatalf("server.New(repo_keyfile): %v", err)
		}
		defer func() { _ = srv.Close() }()

		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()
		hc := ts.Client()

		resp, raw := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/health", "", nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("health status = %d", resp.StatusCode)
		}
		var health struct {
			Indexed bool `json:"indexed"`
		}
		if err := json.Unmarshal(raw, &health); err != nil || !health.Indexed {
			t.Fatalf("expected indexed:true, got %s", raw)
		}

		// Initial startup reindex already indexed snap1.
		resp, raw = doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/snapshots?q=secret", adminTok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /snapshots status = %d (%s)", resp.StatusCode, raw)
		}
		var list1 struct {
			Snapshots []catalog.SnapshotSummary `json:"snapshots"`
		}
		if err := json.Unmarshal(raw, &list1); err != nil {
			t.Fatal(err)
		}
		if len(list1.Snapshots) != 1 || list1.Snapshots[0].SnapshotID != snap1.SnapshotID {
			t.Fatalf("got snapshots %+v, want %s", list1.Snapshots, snap1.SnapshotID)
		}

		// Write another encrypted snapshot directly to disk (e.g. out-of-band SFTP upload).
		snap2, err := eng.Save(ctx, snapshot.SaveOptions{
			Path:   filepath.Join(srcDir, "second.yaml"),
			Reason: "out-of-band sftp upload",
		})
		if err != nil {
			t.Fatal(err)
		}

		resp, raw = doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/admin/reindex", adminTok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST /admin/reindex status = %d (%s)", resp.StatusCode, raw)
		}
		var reindexRes struct {
			Reindexed int `json:"reindexed"`
		}
		if err := json.Unmarshal(raw, &reindexRes); err != nil || reindexRes.Reindexed != 2 {
			t.Fatalf("reindex = %s (err=%v), want 2", raw, err)
		}

		resp, raw = doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/snapshots?q=sftp", adminTok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /snapshots?q=sftp status = %d (%s)", resp.StatusCode, raw)
		}
		var list2 struct {
			Snapshots []catalog.SnapshotSummary `json:"snapshots"`
		}
		if err := json.Unmarshal(raw, &list2); err != nil {
			t.Fatal(err)
		}
		if len(list2.Snapshots) != 1 || list2.Snapshots[0].SnapshotID != snap2.SnapshotID {
			t.Fatalf("got snapshots %+v, want %s", list2.Snapshots, snap2.SnapshotID)
		}
	})
}

func TestExportRecoveryKit(t *testing.T) {
	dek1, keyID1, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatal(err)
	}
	dek2, keyID2, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	keyPath1 := filepath.Join(tmpDir, "cloud1.key")
	keyPath2 := filepath.Join(tmpDir, "atrest.key")
	if err := crypto.SaveKeyFile(keyPath1, dek1); err != nil {
		t.Fatal(err)
	}
	if err := crypto.SaveKeyFile(keyPath2, dek2); err != nil {
		t.Fatal(err)
	}

	_, tokHash, err := server.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}

	cfg := server.Config{
		DataDir:       filepath.Join(tmpDir, "data"),
		AtRestKeyFile: keyPath2,
		Tokens: []server.TokenRule{
			{Name: "client", TokenHash: tokHash, Scopes: []string{"read", "write"}},
		},
		Offload: []server.OffloadTarget{
			{
				Name:     "offload-s3",
				Interval: "15m",
				Remote: config.RemoteConfig{
					Name:         "cloud-s3",
					Type:         "s3",
					Endpoint:     "https://user:url-secret-pass@s3.example.com",
					Bucket:       "bakguard-dr",
					Region:       "us-east-1",
					Encrypt:      true,
					KeyFile:      keyPath1,
					ClientSecret: "do-not-leak-oauth-secret",
				},
			},
		},
	}

	outPath := filepath.Join(tmpDir, "recovery", "kit.json")
	if err := server.ExportRecoveryKit(cfg, outPath); err != nil {
		t.Fatalf("ExportRecoveryKit: %v", err)
	}

	info, err := os.Stat(outPath)
	if err != nil {
		t.Fatalf("Stat(%s): %v", outPath, err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("recovery kit mode = %o, want 0600", info.Mode().Perm())
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, forbidden := range []string{tokHash, "do-not-leak-oauth-secret", "url-secret-pass"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("recovery kit leaked secret %q", forbidden)
		}
	}

	var kit server.RecoveryKit
	if err := json.Unmarshal(raw, &kit); err != nil {
		t.Fatalf("unmarshal recovery kit: %v", err)
	}
	if kit.AtRestKey == nil || kit.AtRestKey.KeyID != keyID2 {
		t.Fatalf("AtRestKey = %+v, want key_id %s", kit.AtRestKey, keyID2)
	}
	if len(kit.OffloadTargets) != 1 {
		t.Fatalf("OffloadTargets len = %d, want 1", len(kit.OffloadTargets))
	}
	gotTarget := kit.OffloadTargets[0]
	if gotTarget.Remote.Bucket != "bakguard-dr" || gotTarget.Key == nil || gotTarget.Key.KeyID != keyID1 {
		t.Fatalf("unexpected offload target in kit: %+v", gotTarget)
	}
	decodedDEK, err := base64.StdEncoding.DecodeString(gotTarget.Key.DEKB64)
	if err != nil || !bytes.Equal(decodedDEK, dek1) {
		t.Fatalf("decoded DEK mismatch (err=%v)", err)
	}
}

func TestLoadServerConfigRestartAtRestAndGC(t *testing.T) {
	ctx := context.Background()
	dek, _, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")
	keyPath := filepath.Join(tmpDir, "at-rest.key")
	if err := crypto.SaveKeyFile(keyPath, dek); err != nil {
		t.Fatal(err)
	}
	adminTok, adminHash, err := server.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}

	yamlCfg := "data_dir: " + dataDir + "\n" +
		"at_rest_keyfile: " + keyPath + "\n" +
		"gc_grace_window: -1ns\n" +
		"tokens:\n" +
		"  - name: admin\n" +
		"    token_hash: " + adminHash + "\n" +
		"    scopes: [admin]\n"
	cfgPath := filepath.Join(tmpDir, "server.yaml")
	if err := os.WriteFile(cfgPath, []byte(yamlCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := server.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.ListenAddr != server.DefaultListenAddr || cfg.MaxFileSize != server.DefaultMaxFileSize {
		t.Fatalf("LoadConfig defaults not applied: %+v", cfg)
	}
	if cfg.IndexDB != filepath.Join(dataDir, "server-index.db") {
		t.Fatalf("LoadConfig IndexDB = %q", cfg.IndexDB)
	}

	// Boot 1: upload an orphan blob and a live snapshot.
	srv1, err := server.New(*cfg)
	if err != nil {
		t.Fatalf("server.New boot 1: %v", err)
	}
	ts1 := httptest.NewServer(srv1.Handler())
	hc := ts1.Client()

	orphanWire, orphanSHA := makePlainBKG1(t, []byte("orphan blob payload"))
	liveWire, liveSHA := makePlainBKG1(t, []byte("live blob payload"))
	for sha, wire := range map[string][]byte{orphanSHA: orphanWire, liveSHA: liveWire} {
		resp, raw := doJSONReq(t, hc, http.MethodPut, ts1.URL+"/api/v1/blobs/"+sha, adminTok, wire, "application/octet-stream")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT blob %s status = %d (%s)", sha, resp.StatusCode, raw)
		}
	}
	snap := cas.ManifestV1{
		SchemaVersion:  1,
		SnapshotID:     "01K5X8M4R9A2B3C4D5E6F7G8ZZ",
		CreatedAt:      time.Now().UTC(),
		HostID:         "restart-host",
		SourcePath:     "/etc/hosts",
		SourceType:     "file",
		RetentionClass: cas.RetentionWorking,
		ContentHash:    "sha256:" + liveSHA,
		TotalSize:      17,
		FileCount:      1,
		Entries:        []cas.Entry{{RelPath: "hosts", Size: 17, SHA256: liveSHA, ModTime: time.Now().UTC()}},
	}
	snapBytes, _ := json.Marshal(snap)
	resp, raw := doJSONReq(t, hc, http.MethodPost, ts1.URL+"/api/v1/snapshots", adminTok, snapBytes, "application/json")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST snapshot status = %d (%s)", resp.StatusCode, raw)
	}

	ts1.Close()
	if err := srv1.Close(); err != nil {
		t.Fatalf("srv1.Close: %v", err)
	}

	// Boot 2: restart server on same at_rest_keyfile DataDir.
	srv2, err := server.New(*cfg)
	if err != nil {
		t.Fatalf("server.New boot 2: %v", err)
	}
	defer func() { _ = srv2.Close() }()
	ts2 := httptest.NewServer(srv2.Handler())
	defer ts2.Close()

	// Wire repo config still advertises Mode 2 "none".
	resp, raw = doJSONReq(t, ts2.Client(), http.MethodGet, ts2.URL+"/api/v1/repo", adminTok, nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /repo boot 2 status = %d (%s)", resp.StatusCode, raw)
	}
	var rc cas.RepoConfig
	if err := json.Unmarshal(raw, &rc); err != nil || rc.Encryption.Mode != cas.EncryptionModeNone {
		t.Fatalf("unexpected boot 2 /repo: %s (err=%v)", raw, err)
	}

	// Live blob still readable as valid plain BKG1.
	resp, gotWire := doJSONReq(t, ts2.Client(), http.MethodGet, ts2.URL+"/api/v1/blobs/"+liveSHA, adminTok, nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET live blob boot 2 status = %d", resp.StatusCode)
	}
	var plain bytes.Buffer
	st, err := crypto.DecodeStream(&plain, bytes.NewReader(gotWire), crypto.DecodeOptions{})
	if err != nil || st.PlainSHA256 != liveSHA {
		t.Fatalf("DecodeStream boot 2 failed: %v (sha=%s)", err, st.PlainSHA256)
	}

	// GC removes orphan blob while keeping live blob.
	resp, raw = doJSONReq(t, ts2.Client(), http.MethodPost, ts2.URL+"/api/v1/gc?grace=0s", adminTok, nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /gc status = %d (%s)", resp.StatusCode, raw)
	}
	var gcRes snapshot.GCResult
	if err := json.Unmarshal(raw, &gcRes); err != nil {
		t.Fatal(err)
	}
	if len(gcRes.DeletedBlobs) != 1 || gcRes.DeletedBlobs[0] != orphanSHA || gcRes.LiveBlobs != 1 {
		t.Fatalf("unexpected GCResult: %+v", gcRes)
	}
	_ = ctx
}

func TestServerRound1CriticalAndImportantFixes(t *testing.T) {
	ctx := context.Background()

	_, readHash, err := server.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	writeTok, writeHash, err := server.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	adminTok, adminHash, err := server.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	hostATok, hostAHash, err := server.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	hostAAdminTok, hostAAdminHash, err := server.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}

	rules := []server.TokenRule{
		{Name: "reader", TokenHash: readHash, Scopes: []string{"read"}},
		{Name: "writer", TokenHash: writeHash, Scopes: []string{"read", "write"}},
		{Name: "admin", TokenHash: adminHash, Scopes: []string{"admin"}},
		{Name: "host-a-rw", TokenHash: hostAHash, Scopes: []string{"read", "write"}, HostPrefix: "host-a"},
		{Name: "host-a-admin", TokenHash: hostAAdminHash, Scopes: []string{"admin"}, HostPrefix: "host-a"},
	}

	t.Run("ObjectsIsolationAndReservedKeys", func(t *testing.T) {
		srv, err := server.New(server.Config{DataDir: t.TempDir(), Tokens: rules})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()
		hc := ts.Client()

		// Reserved paths must be blocked even for unrestricted admin token.
		for _, reserved := range []string{
			"repo.json",
			"locks/gc-active.json",
			"blobs/anything",
			"blobs/sha256/ab/cd/test-object",
			"manifests/host-a/snap.json",
			"server-index.db",
			"server-index.db-wal",
		} {
			resp, _ := doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/objects/"+reserved, adminTok, []byte("x"), "application/octet-stream")
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("PUT /objects/%s status = %d, want 403", reserved, resp.StatusCode)
			}
			respGet, _ := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/objects/"+reserved, adminTok, nil, "")
			if respGet.StatusCode != http.StatusForbidden {
				t.Fatalf("GET /objects/%s status = %d, want 403", reserved, respGet.StatusCode)
			}
		}

		// Admin creates unscoped and host-b objects.
		resp, _ := doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/objects/global/note.txt", adminTok, []byte("g"), "application/octet-stream")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("admin PUT /objects/global/note.txt = %d", resp.StatusCode)
		}
		resp, _ = doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/objects/host-b/note.txt", adminTok, []byte("b"), "application/octet-stream")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("admin PUT /objects/host-b/note.txt = %d", resp.StatusCode)
		}
		resp, _ = doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/objects/host-ab/note.txt", adminTok, []byte("ab"), "application/octet-stream")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("admin PUT /objects/host-ab/note.txt = %d", resp.StatusCode)
		}

		// host-a token can write/read strictly under host-a/ and cannot access host-b/, host-ab/, or global/.
		resp, _ = doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/objects/host-a/note.txt", hostATok, []byte("a"), "application/octet-stream")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("hostA PUT own object = %d", resp.StatusCode)
		}
		for _, forbidden := range []string{"global/note.txt", "host-b/note.txt", "host-ab/note.txt"} {
			for _, m := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete} {
				var body []byte
				if m == http.MethodPut {
					body = []byte("x")
				}
				resp, _ := doJSONReq(t, hc, m, ts.URL+"/api/v1/objects/"+forbidden, hostATok, body, "application/octet-stream")
				if resp.StatusCode != http.StatusForbidden {
					t.Fatalf("hostA %s /objects/%s status = %d, want 403", m, forbidden, resp.StatusCode)
				}
			}
		}

		// List prefix outside host-a/ rejected (403); unfiltered list returns only host-a/ objects.
		resp, _ = doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/objects?prefix=host-b/", hostATok, nil, "")
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("hostA GET /objects?prefix=host-b/ status = %d, want 403", resp.StatusCode)
		}
		resp, raw := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/objects", hostATok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("hostA GET /objects status = %d", resp.StatusCode)
		}
		var listRes struct {
			Objects []struct {
				Key string `json:"Key"`
			} `json:"objects"`
		}
		if err := json.Unmarshal(raw, &listRes); err != nil {
			t.Fatal(err)
		}
		if len(listRes.Objects) != 1 || listRes.Objects[0].Key != "host-a/note.txt" {
			t.Fatalf("hostA /objects = %+v, want only host-a/note.txt", listRes.Objects)
		}
	})

	t.Run("BlobHostIsolationAndDeleteAdminOnlyAndStats", func(t *testing.T) {
		srv, err := server.New(server.Config{DataDir: t.TempDir(), Tokens: rules})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()
		hc := ts.Client()

		blobAWire, blobASHA := makePlainBKG1(t, []byte("host-a-secret-payload"))
		blobBWire, blobBSHA := makePlainBKG1(t, bytes.Repeat([]byte("B"), 4096))

		for sha, wire := range map[string][]byte{blobASHA: blobAWire, blobBSHA: blobBWire} {
			resp, raw := doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/blobs/"+sha, writeTok, wire, "application/octet-stream")
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("PUT blob %s = %d (%s)", sha, resp.StatusCode, raw)
			}
		}

		snapA := cas.ManifestV1{
			SchemaVersion:  1,
			SnapshotID:     "01K5X8M4R9A2B3C4D5E6F7G8A1",
			CreatedAt:      time.Now().UTC(),
			HostID:         "host-a-1",
			SourcePath:     "/a",
			SourceType:     "file",
			RetentionClass: cas.RetentionWorking,
			ContentHash:    "sha256:" + blobASHA,
			TotalSize:      21,
			FileCount:      1,
			Entries:        []cas.Entry{{RelPath: "a", Size: 21, SHA256: blobASHA, ModTime: time.Now().UTC()}},
		}
		snapB := cas.ManifestV1{
			SchemaVersion:  1,
			SnapshotID:     "01K5X8M4R9A2B3C4D5E6F7G8B1",
			CreatedAt:      time.Now().UTC(),
			HostID:         "host-b-1",
			SourcePath:     "/b",
			SourceType:     "file",
			RetentionClass: cas.RetentionWorking,
			ContentHash:    "sha256:" + blobBSHA,
			TotalSize:      4096,
			FileCount:      1,
			Entries:        []cas.Entry{{RelPath: "b", Size: 4096, SHA256: blobBSHA, ModTime: time.Now().UTC()}},
		}
		for _, snap := range []cas.ManifestV1{snapA, snapB} {
			b, _ := json.Marshal(snap)
			resp, raw := doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/snapshots", writeTok, b, "application/json")
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("POST snap %s = %d (%s)", snap.SnapshotID, resp.StatusCode, raw)
			}
		}

		// DELETE /api/v1/blobs/{sha} restricted to ScopeAdmin with empty HostPrefix.
		for name, tok := range map[string]string{
			"write":      writeTok,
			"host-a-rw":  hostATok,
			"host-a-adm": hostAAdminTok,
		} {
			resp, _ := doJSONReq(t, hc, http.MethodDelete, ts.URL+"/api/v1/blobs/"+blobASHA, tok, nil, "")
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("%s token DELETE /blobs status = %d, want 403", name, resp.StatusCode)
			}
		}

		// host-a token GET /api/v1/blobs lists only host-a's blob.
		resp, raw := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/blobs", hostATok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("hostA GET /blobs status = %d (%s)", resp.StatusCode, raw)
		}
		var blobList struct {
			Objects []struct {
				Key string `json:"Key"`
			} `json:"objects"`
		}
		if err := json.Unmarshal(raw, &blobList); err != nil {
			t.Fatal(err)
		}
		wantKeyA, _ := cas.BlobKey(blobASHA)
		if len(blobList.Objects) != 1 || blobList.Objects[0].Key != wantKeyA {
			t.Fatalf("hostA GET /blobs = %+v, want only %s", blobList.Objects, wantKeyA)
		}

		// host-a token cannot HEAD/GET host-b's blob, can HEAD/GET host-a's blob.
		resp, _ = doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/blobs/"+blobBSHA, hostATok, nil, "")
		if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusNotFound {
			t.Fatalf("hostA GET hostB blob status = %d, want 403 or 404", resp.StatusCode)
		}
		resp, _ = doJSONReq(t, hc, http.MethodHead, ts.URL+"/api/v1/blobs/"+blobBSHA, hostATok, nil, "")
		if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusNotFound {
			t.Fatalf("hostA HEAD hostB blob status = %d, want 403 or 404", resp.StatusCode)
		}
		resp, _ = doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/blobs/"+blobASHA, hostATok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("hostA GET own blob status = %d, want 200", resp.StatusCode)
		}

		// Important 6: GET /api/v1/stats for host-a must not leak global blob count or disk size.
		resp, globalRaw := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/stats", adminTok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatal(resp.StatusCode)
		}
		resp, scopedRaw := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/stats", hostATok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatal(resp.StatusCode)
		}
		var globalStats, scopedStats server.StatsResponse
		_ = json.Unmarshal(globalRaw, &globalStats)
		_ = json.Unmarshal(scopedRaw, &scopedStats)
		if globalStats.UniqueBlobCount != 2 || scopedStats.UniqueBlobCount != 1 {
			t.Fatalf("stats unique blob count leak: global=%d scoped=%d", globalStats.UniqueBlobCount, scopedStats.UniqueBlobCount)
		}
		if scopedStats.BlobDiskSize != int64(len(blobAWire)) || scopedStats.BlobDiskSize >= globalStats.BlobDiskSize {
			t.Fatalf("stats blob_disk_size leak: scoped=%d global=%d want=%d", scopedStats.BlobDiskSize, globalStats.BlobDiskSize, len(blobAWire))
		}

		// Unrestricted admin CAN delete blob.
		resp, _ = doJSONReq(t, hc, http.MethodDelete, ts.URL+"/api/v1/blobs/"+blobBSHA, adminTok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("unrestricted admin DELETE /blobs status = %d, want 200", resp.StatusCode)
		}
	})

	t.Run("OpaqueRelayHostPrefixDeniesBlobs", func(t *testing.T) {
		encDir := t.TempDir()
		st, err := local.New("aio", "local", encDir)
		if err != nil {
			t.Fatal(err)
		}
		dek, _, _ := crypto.GenerateDEK()
		if _, err := cas.InitRepo(ctx, st, cas.InitOptions{Encrypt: true, DEK: dek}); err != nil {
			t.Fatal(err)
		}
		srv, err := server.New(server.Config{DataDir: encDir, Tokens: rules})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()
		hc := ts.Client()

		fakeSHA := strings.Repeat("a", 64)
		resp, _ := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/blobs", hostATok, nil, "")
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("opaque relay hostPrefix GET /blobs status = %d, want 403", resp.StatusCode)
		}
		resp, _ = doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/blobs/"+fakeSHA, hostATok, nil, "")
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("opaque relay hostPrefix GET /blobs/{sha} status = %d, want 403", resp.StatusCode)
		}
		resp, _ = doJSONReq(t, hc, http.MethodHead, ts.URL+"/api/v1/blobs/"+fakeSHA, hostATok, nil, "")
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("opaque relay hostPrefix HEAD /blobs/{sha} status = %d, want 403", resp.StatusCode)
		}
	})

	t.Run("CrossHostSnapshotIDHijackBlocked", func(t *testing.T) {
		srv, err := server.New(server.Config{DataDir: t.TempDir(), Tokens: rules})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()
		hc := ts.Client()

		sharedID := "01K5X8M4R9A2B3C4D5E6F7HIJK"
		orig := cas.ManifestV1{
			SchemaVersion:  1,
			SnapshotID:     sharedID,
			CreatedAt:      time.Now().UTC(),
			HostID:         "host-b-victim",
			SourcePath:     "/victim",
			SourceType:     "file",
			RetentionClass: cas.RetentionArchive,
			ContentHash:    "sha256:" + strings.Repeat("b", 64),
			TotalSize:      10,
			FileCount:      1,
		}
		origBytes, _ := json.Marshal(orig)
		resp, raw := doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/snapshots", writeTok, origBytes, "application/json")
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("seed victim snapshot = %d (%s)", resp.StatusCode, raw)
		}

		// Attacker with host-a token tries POST /snapshots and PUT /manifests/host-a-evil/<sharedID>.
		evilA := orig
		evilA.HostID = "host-a-evil"
		evilA.SourcePath = "/hijacked"
		evilABytes, _ := json.Marshal(evilA)

		resp, _ = doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/snapshots", hostATok, evilABytes, "application/json")
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("hostA hijack POST /snapshots status = %d, want 403", resp.StatusCode)
		}
		resp, _ = doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/manifests/host-a-evil/"+sharedID, hostATok, evilABytes, "application/json")
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("hostA hijack PUT /manifests status = %d, want 403", resp.StatusCode)
		}

		// Even unrestricted write token cannot hijack or delete host-b's catalog row via host-c.
		evilC := orig
		evilC.HostID = "host-c-other"
		evilCBytes, _ := json.Marshal(evilC)
		resp, _ = doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/snapshots", writeTok, evilCBytes, "application/json")
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("cross-host collision POST /snapshots status = %d, want 409", resp.StatusCode)
		}
		resp, _ = doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/manifests/host-c-other/"+sharedID, writeTok, evilCBytes, "application/json")
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("cross-host collision PUT /manifests status = %d, want 409", resp.StatusCode)
		}
		resp, _ = doJSONReq(t, hc, http.MethodDelete, ts.URL+"/api/v1/manifests/host-c-other/"+sharedID, writeTok, nil, "")
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("cross-host collision DELETE /manifests status = %d, want 409", resp.StatusCode)
		}

		// Verify victim snapshot remains intact.
		resp, raw = doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/snapshots/"+sharedID, adminTok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET victim snapshot = %d (%s)", resp.StatusCode, raw)
		}
		var got cas.ManifestV1
		_ = json.Unmarshal(raw, &got)
		if got.HostID != "host-b-victim" || got.SourcePath != "/victim" {
			t.Fatalf("victim snapshot mutated: %+v", got)
		}
	})

	t.Run("RepoPutDeleteHardening", func(t *testing.T) {
		srv, err := server.New(server.Config{DataDir: t.TempDir(), Tokens: rules})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()
		hc := ts.Client()

		origCfg := srv.Repo().Config()
		updatedCfg := origCfg
		updatedCfg.RepoID = "updated-repo-id"
		updatedBytes, _ := json.Marshal(updatedCfg)

		// Write token and host-scoped admin token rejected on PUT/DELETE /repo.
		for _, tok := range []string{writeTok, hostAAdminTok} {
			resp, _ := doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/repo", tok, updatedBytes, "application/json")
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("PUT /repo with non-global-admin status = %d, want 403", resp.StatusCode)
			}
			respDel, _ := doJSONReq(t, hc, http.MethodDelete, ts.URL+"/api/v1/repo", tok, nil, "")
			if respDel.StatusCode != http.StatusForbidden {
				t.Fatalf("DELETE /repo with non-global-admin status = %d, want 403", respDel.StatusCode)
			}
		}

		// Admin cannot DELETE initialized repo.json.
		respDel, _ := doJSONReq(t, hc, http.MethodDelete, ts.URL+"/api/v1/repo", adminTok, nil, "")
		if respDel.StatusCode != http.StatusForbidden && respDel.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("admin DELETE /repo status = %d, want 403 or 405", respDel.StatusCode)
		}

		// Invalid schema or non-JSON rejected with 400.
		resp, _ := doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/repo", adminTok, []byte("not-json"), "application/octet-stream")
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("PUT /repo non-json status = %d, want 400", resp.StatusCode)
		}
		badSchema := origCfg
		badSchema.SchemaVersion = 99
		badSchemaBytes, _ := json.Marshal(badSchema)
		resp, _ = doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/repo", adminTok, badSchemaBytes, "application/json")
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("PUT /repo bad schema status = %d, want 400", resp.StatusCode)
		}

		// Changing encryption settings rejected with 409 Conflict.
		encChange := origCfg
		encChange.Encryption = cas.EncryptionMeta{Mode: cas.EncryptionModeAES256GCM, KeyID: "0123456789abcdef"}
		encChangeBytes, _ := json.Marshal(encChange)
		resp, _ = doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/repo", adminTok, encChangeBytes, "application/json")
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("PUT /repo encryption change status = %d, want 409", resp.StatusCode)
		}

		// Valid non-encryption metadata update succeeds and updates in-memory Repo().
		resp, raw := doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/repo", adminTok, updatedBytes, "application/json")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT /repo valid update status = %d (%s)", resp.StatusCode, raw)
		}
		if srv.Repo().Config().RepoID != "updated-repo-id" {
			t.Fatalf("in-memory Repo().Config().RepoID = %q, want updated-repo-id", srv.Repo().Config().RepoID)
		}
	})

	t.Run("NonJSONManifestRejectedInAllIndexedModes", func(t *testing.T) {
		// Mode 2 plain.
		srvPlain, err := server.New(server.Config{DataDir: t.TempDir(), Tokens: rules})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srvPlain.Close() }()
		tsPlain := httptest.NewServer(srvPlain.Handler())
		defer tsPlain.Close()

		resp, _ := doJSONReq(t, tsPlain.Client(), http.MethodPut, tsPlain.URL+"/api/v1/manifests/host-a/bad-snap", writeTok, []byte("plain non-json garbage"), "application/octet-stream")
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Mode 2 plain PUT non-JSON manifest status = %d, want 400", resp.StatusCode)
		}
		if _, err := srvPlain.Reindex(ctx); err != nil {
			t.Fatalf("Reindex poisoned after rejected non-JSON manifest: %v", err)
		}

		// Mode 2 at-rest.
		dek, _, _ := crypto.GenerateDEK()
		atRestKey := filepath.Join(t.TempDir(), "atrest.key")
		if err := crypto.SaveKeyFile(atRestKey, dek); err != nil {
			t.Fatal(err)
		}
		srvAtRest, err := server.New(server.Config{DataDir: t.TempDir(), AtRestKeyFile: atRestKey, Tokens: rules})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srvAtRest.Close() }()
		tsAtRest := httptest.NewServer(srvAtRest.Handler())
		defer tsAtRest.Close()

		resp, _ = doJSONReq(t, tsAtRest.Client(), http.MethodPut, tsAtRest.URL+"/api/v1/manifests/host-a/bad-snap", writeTok, []byte("plain non-json garbage"), "application/octet-stream")
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Mode 2 at-rest PUT non-JSON manifest status = %d, want 400", resp.StatusCode)
		}

		// Mode 1 indexed.
		encDir := t.TempDir()
		st, err := local.New("aio", "local", encDir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cas.InitRepo(ctx, st, cas.InitOptions{Encrypt: true, DEK: dek}); err != nil {
			t.Fatal(err)
		}
		srvMode1, err := server.New(server.Config{DataDir: encDir, RepoKeyFile: atRestKey, Tokens: rules})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srvMode1.Close() }()
		tsMode1 := httptest.NewServer(srvMode1.Handler())
		defer tsMode1.Close()

		manKey, _ := cas.ManifestKey("host-a", "bad-snap")
		encNonJSON, _ := makeEncryptedBKG1(t, []byte("not json"), dek, manKey)
		resp, _ = doJSONReq(t, tsMode1.Client(), http.MethodPut, tsMode1.URL+"/api/v1/manifests/host-a/bad-snap", writeTok, encNonJSON, "application/octet-stream")
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Mode 1 indexed PUT non-JSON manifest status = %d, want 400", resp.StatusCode)
		}
	})

	t.Run("ManifestNullAndMissingSchemaRejected", func(t *testing.T) {
		badPayloads := []struct {
			name string
			body string
		}{
			{name: "null", body: "null"},
			{name: "empty_obj", body: "{}"},
			{name: "missing_schema", body: `{"host_id":"host-a","snapshot_id":"bad-snap"}`},
			{name: "zero_schema", body: `{"schema_version":0,"host_id":"host-a","snapshot_id":"bad-snap"}`},
			{name: "missing_host", body: `{"schema_version":1,"snapshot_id":"bad-snap"}`},
			{name: "missing_id", body: `{"schema_version":1,"host_id":"host-a"}`},
			{name: "array", body: "[]"},
		}

		// Mode 2 plain.
		srvPlain, err := server.New(server.Config{DataDir: t.TempDir(), Tokens: rules})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srvPlain.Close() }()
		tsPlain := httptest.NewServer(srvPlain.Handler())
		defer tsPlain.Close()

		for _, tc := range badPayloads {
			resp, _ := doJSONReq(t, tsPlain.Client(), http.MethodPut, tsPlain.URL+"/api/v1/manifests/host-a/bad-snap", writeTok, []byte(tc.body), "application/json")
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("Mode 2 plain PUT /manifests (%s) status = %d, want 400", tc.name, resp.StatusCode)
			}
			respPost, _ := doJSONReq(t, tsPlain.Client(), http.MethodPost, tsPlain.URL+"/api/v1/snapshots", writeTok, []byte(tc.body), "application/json")
			if respPost.StatusCode != http.StatusBadRequest {
				t.Fatalf("Mode 2 plain POST /snapshots (%s) status = %d, want 400", tc.name, respPost.StatusCode)
			}
		}
		if _, err := srvPlain.Reindex(ctx); err != nil {
			t.Fatalf("Reindex poisoned after bad manifest payloads (Mode 2 plain): %v", err)
		}

		// Mode 1 indexed.
		dek, _, _ := crypto.GenerateDEK()
		keyPath := filepath.Join(t.TempDir(), "mode1.key")
		if err := crypto.SaveKeyFile(keyPath, dek); err != nil {
			t.Fatal(err)
		}
		encDir := t.TempDir()
		st, _ := local.New("aio", "local", encDir)
		if _, err := cas.InitRepo(ctx, st, cas.InitOptions{Encrypt: true, DEK: dek}); err != nil {
			t.Fatal(err)
		}
		srvMode1, err := server.New(server.Config{DataDir: encDir, RepoKeyFile: keyPath, Tokens: rules})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srvMode1.Close() }()
		tsMode1 := httptest.NewServer(srvMode1.Handler())
		defer tsMode1.Close()

		manKey, _ := cas.ManifestKey("host-a", "bad-snap")
		for _, tc := range badPayloads {
			encBad, _ := makeEncryptedBKG1(t, []byte(tc.body), dek, manKey)
			resp, _ := doJSONReq(t, tsMode1.Client(), http.MethodPut, tsMode1.URL+"/api/v1/manifests/host-a/bad-snap", writeTok, encBad, "application/octet-stream")
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("Mode 1 indexed PUT /manifests (%s) status = %d, want 400", tc.name, resp.StatusCode)
			}
		}
		if _, err := srvMode1.Reindex(ctx); err != nil {
			t.Fatalf("Reindex poisoned after bad manifest payloads (Mode 1 indexed): %v", err)
		}
	})

	t.Run("Mode1IndexedManifestDecompressionBomb", func(t *testing.T) {
		encDir := t.TempDir()
		dek, _, err := crypto.GenerateDEK()
		if err != nil {
			t.Fatal(err)
		}
		keyPath := filepath.Join(t.TempDir(), "repo.key")
		if err := crypto.SaveKeyFile(keyPath, dek); err != nil {
			t.Fatal(err)
		}
		st, err := local.New("aio", "local", encDir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cas.InitRepo(ctx, st, cas.InitOptions{Encrypt: true, DEK: dek}); err != nil {
			t.Fatal(err)
		}

		srv, err := server.New(server.Config{DataDir: encDir, RepoKeyFile: keyPath, Tokens: rules})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()

		manKey, _ := cas.ManifestKey("host-a", "bomb-manifest")
		hugePlain := bytes.Repeat([]byte(" "), 33<<20) // 33 MiB > 32 MiB maxJSONBodyBytes, tiny compressed!
		bombWire, _ := makeEncryptedBKG1(t, hugePlain, dek, manKey)
		if len(bombWire) > 1<<20 {
			t.Fatalf("expected compact encrypted bomb, got %d bytes", len(bombWire))
		}
		resp, _ := doJSONReq(t, ts.Client(), http.MethodPut, ts.URL+"/api/v1/manifests/host-a/bomb-manifest", writeTok, bombWire, "application/octet-stream")
		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("PUT encrypted manifest bomb status = %d, want 413", resp.StatusCode)
		}
	})

	t.Run("SymlinkedDataDirExcludesIndexDB", func(t *testing.T) {
		base := t.TempDir()
		realData := filepath.Join(base, "real-data")
		if err := os.MkdirAll(realData, 0o700); err != nil {
			t.Fatal(err)
		}
		linkData := filepath.Join(base, "link-data")
		if err := os.Symlink(realData, linkData); err != nil {
			t.Skipf("symlinks unsupported: %v", err)
		}

		dbPath := filepath.Join(realData, "server-index.db")
		srv, err := server.New(server.Config{
			DataDir: linkData,
			IndexDB: dbPath,
			Tokens:  rules,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()
		hc := ts.Client()

		for _, key := range []string{"server-index.db", "server-index.db-wal", "server-index.db-shm"} {
			resp, _ := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/objects/"+key, adminTok, nil, "")
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("GET /objects/%s through symlinked DataDir status = %d, want 403", key, resp.StatusCode)
			}
		}

		resp, raw := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/objects", adminTok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatal(resp.StatusCode)
		}
		if strings.Contains(string(raw), "server-index.db") {
			t.Fatalf("object listing leaked index db: %s", raw)
		}
	})

	t.Run("ConcurrentReindexAndMutations", func(t *testing.T) {
		srv, err := server.New(server.Config{DataDir: t.TempDir(), Tokens: rules})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()
		hc := ts.Client()

		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				_, _ = srv.Reindex(ctx)
			}
		}()
		for w := 0; w < 3; w++ {
			w := w
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 10; i++ {
					id := fmt.Sprintf("01K5X8M4R9A2B3C4D5W%dI%02d", w, i)
					m := cas.ManifestV1{
						SchemaVersion:  1,
						SnapshotID:     id,
						CreatedAt:      time.Now().UTC(),
						HostID:         fmt.Sprintf("host-a-%d", w),
						SourcePath:     "/work/f",
						SourceType:     "file",
						RetentionClass: cas.RetentionWorking,
						ContentHash:    "sha256:" + strings.Repeat("1", 64),
						TotalSize:      1,
						FileCount:      1,
					}
					b, _ := json.Marshal(m)
					if i%2 == 0 {
						resp, _ := doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/snapshots", writeTok, b, "application/json")
						if resp.StatusCode != http.StatusCreated {
							t.Errorf("concurrent POST snapshot = %d", resp.StatusCode)
						}
					} else {
						resp, _ := doJSONReq(t, hc, http.MethodPut, ts.URL+"/api/v1/manifests/"+m.HostID+"/"+m.SnapshotID, writeTok, b, "application/json")
						if resp.StatusCode != http.StatusOK {
							t.Errorf("concurrent PUT manifest = %d", resp.StatusCode)
						}
					}
					if i%5 == 0 {
						delID := id + "-ephemeral"
						delM := m
						delM.SnapshotID = delID
						delB, _ := json.Marshal(delM)
						_, _ = doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/snapshots", writeTok, delB, "application/json")
						respDel, _ := doJSONReq(t, hc, http.MethodDelete, ts.URL+"/api/v1/snapshots/"+delID, writeTok, nil, "")
						if respDel.StatusCode != http.StatusOK {
							t.Errorf("concurrent DELETE snapshot = %d", respDel.StatusCode)
						}
					}
				}
			}()
		}
		wg.Wait()

		// All 30 snapshots must survive and be indexed.
		resp, raw := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/snapshots", adminTok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatal(resp.StatusCode)
		}
		var listRes struct {
			Snapshots []catalog.SnapshotSummary `json:"snapshots"`
		}
		_ = json.Unmarshal(raw, &listRes)
		if len(listRes.Snapshots) != 30 {
			t.Fatalf("after concurrent mutations+reindex got %d snapshots, want 30", len(listRes.Snapshots))
		}
	})

	t.Run("AtRestCorruptBlobAbortsHTTPStream", func(t *testing.T) {
		dek, _, err := crypto.GenerateDEK()
		if err != nil {
			t.Fatal(err)
		}
		keyPath := filepath.Join(t.TempDir(), "atrest.key")
		if err := crypto.SaveKeyFile(keyPath, dek); err != nil {
			t.Fatal(err)
		}
		dataDir := t.TempDir()
		srv, err := server.New(server.Config{
			DataDir:       dataDir,
			AtRestKeyFile: keyPath,
			Tokens:        rules,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()

		// Multi-chunk (>1 MiB) pseudo-random incompressible payload so headers and first chunk
		// flush over HTTP before the corrupted final chunk triggers mid-stream abort.
		multiChunk := make([]byte, crypto.DefaultChunkSize+64*1024)
		for i := range multiChunk {
			multiChunk[i] = byte((i*31 + i/257) & 0xff)
		}
		smallChunk := bytes.Repeat([]byte("corrupt-stream-check-"), 200)

		for _, tc := range []struct {
			name    string
			payload []byte
		}{
			{name: "small", payload: smallChunk},
			{name: "multichunk", payload: multiChunk},
		} {
			t.Run(tc.name, func(t *testing.T) {
				wire, shaHex := makePlainBKG1(t, tc.payload)
				resp, raw := doJSONReq(t, ts.Client(), http.MethodPut, ts.URL+"/api/v1/blobs/"+shaHex, writeTok, wire, "application/octet-stream")
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("PUT blob = %d (%s)", resp.StatusCode, raw)
				}

				blobKey, _ := cas.BlobKey(shaHex)
				diskPath := filepath.Join(dataDir, filepath.FromSlash(blobKey))
				diskBytes, err := os.ReadFile(diskPath)
				if err != nil {
					t.Fatal(err)
				}
				diskBytes[len(diskBytes)-1] ^= 0xff
				if err := os.WriteFile(diskPath, diskBytes, 0o600); err != nil {
					t.Fatal(err)
				}

				req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/blobs/"+shaHex, nil)
				req.Header.Set("Authorization", "Bearer "+writeTok)
				getResp, doErr := ts.Client().Do(req)
				if doErr != nil {
					// Pre-header abort (connection closed cleanly as error).
					return
				}
				defer func() { _ = getResp.Body.Close() }()
				if getResp.StatusCode == http.StatusOK {
					if _, readErr := io.ReadAll(getResp.Body); readErr == nil {
						t.Fatal("expected HTTP stream read error when at-rest blob is corrupted on disk, got clean EOF")
					}
				}
			})
		}
	})

	t.Run("HostPrefixPaginationBeforeLimit", func(t *testing.T) {
		srv, err := server.New(server.Config{DataDir: t.TempDir(), Tokens: rules})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()
		hc := ts.Client()

		baseTime := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
		postSnap := func(id, hostID string, offset time.Duration) {
			t.Helper()
			m := cas.ManifestV1{
				SchemaVersion:  1,
				SnapshotID:     id,
				CreatedAt:      baseTime.Add(offset),
				HostID:         hostID,
				SourcePath:     "/work/" + id,
				SourceType:     "file",
				RetentionClass: cas.RetentionWorking,
				ContentHash:    "sha256:" + strings.Repeat("c", 64),
				TotalSize:      1,
				FileCount:      1,
			}
			b, _ := json.Marshal(m)
			resp, raw := doJSONReq(t, hc, http.MethodPost, ts.URL+"/api/v1/snapshots", writeTok, b, "application/json")
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("POST snapshot %s = %d (%s)", id, resp.StatusCode, raw)
			}
		}

		// 2 older snapshots for host-a, followed by 5 newer snapshots for host-other.
		postSnap("01HOSTLIMIT0000000000000A1", "host-a-1", 1*time.Minute)
		postSnap("01HOSTLIMIT0000000000000A2", "host-a-2", 2*time.Minute)
		for i := 1; i <= 5; i++ {
			postSnap(fmt.Sprintf("01HOSTLIMIT0000000000000O%d", i), "host-other", time.Duration(10+i)*time.Minute)
		}

		resp, raw := doJSONReq(t, hc, http.MethodGet, ts.URL+"/api/v1/snapshots?limit=2", hostATok, nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /snapshots?limit=2 = %d (%s)", resp.StatusCode, raw)
		}
		var listRes struct {
			Snapshots []catalog.SnapshotSummary `json:"snapshots"`
		}
		if err := json.Unmarshal(raw, &listRes); err != nil {
			t.Fatalf("decode /snapshots response: %v", err)
		}
		if len(listRes.Snapshots) != 2 ||
			listRes.Snapshots[0].SnapshotID != "01HOSTLIMIT0000000000000A2" ||
			listRes.Snapshots[1].SnapshotID != "01HOSTLIMIT0000000000000A1" {
			t.Fatalf("hostA GET /snapshots?limit=2 = %+v, want [A2, A1]", listRes.Snapshots)
		}
	})

	t.Run("ServerConfigValidationErrors", func(t *testing.T) {
		dek1, _, err := crypto.GenerateDEK()
		if err != nil {
			t.Fatal(err)
		}
		dek2, _, err := crypto.GenerateDEK()
		if err != nil {
			t.Fatal(err)
		}
		keyDir := t.TempDir()
		key1Path := filepath.Join(keyDir, "key1.key")
		key2Path := filepath.Join(keyDir, "key2.key")
		if err := crypto.SaveKeyFile(key1Path, dek1); err != nil {
			t.Fatal(err)
		}
		if err := crypto.SaveKeyFile(key2Path, dek2); err != nil {
			t.Fatal(err)
		}

		// 1. RepoKeyFile and AtRestKeyFile are mutually exclusive.
		if srv, err := server.New(server.Config{
			DataDir:       t.TempDir(),
			RepoKeyFile:   key1Path,
			AtRestKeyFile: key2Path,
			Tokens:        rules,
		}); err == nil {
			_ = srv.Close()
			t.Fatal("server.New with both RepoKeyFile and AtRestKeyFile succeeded, want error")
		}

		// 2. AtRestKeyFile on existing encrypted repo with mismatched key_id must fail fast (never fall back to opaque-relay).
		encDir := t.TempDir()
		stEnc, err := local.New("enc", "local", encDir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cas.InitRepo(ctx, stEnc, cas.InitOptions{Encrypt: true, DEK: dek1}); err != nil {
			t.Fatal(err)
		}
		if srv, err := server.New(server.Config{
			DataDir:       encDir,
			AtRestKeyFile: key2Path,
			Tokens:        rules,
		}); err == nil {
			_ = srv.Close()
			t.Fatal("server.New with mismatched AtRestKeyFile succeeded (fell back to opaque-relay), want error")
		}

		// 3a. RepoKeyFile on uninitialized/empty directory must fail fast without creating repo.json.
		emptyDir := t.TempDir()
		if srv, err := server.New(server.Config{
			DataDir:     emptyDir,
			RepoKeyFile: key1Path,
			Tokens:      rules,
		}); err == nil {
			_ = srv.Close()
			t.Fatal("server.New with RepoKeyFile on uninitialized dir succeeded, want error")
		}
		if _, statErr := os.Stat(filepath.Join(emptyDir, cas.RepoConfigKey)); !os.IsNotExist(statErr) {
			t.Fatalf("server.New initialized repo.json despite RepoKeyFile error (stat err=%v)", statErr)
		}

		// 3b. RepoKeyFile on existing unencrypted directory must fail fast.
		plainDir := t.TempDir()
		stPlain, err := local.New("plain", "local", plainDir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cas.InitRepo(ctx, stPlain, cas.InitOptions{Encrypt: false}); err != nil {
			t.Fatal(err)
		}
		if srv, err := server.New(server.Config{
			DataDir:     plainDir,
			RepoKeyFile: key1Path,
			Tokens:      rules,
		}); err == nil {
			_ = srv.Close()
			t.Fatal("server.New with RepoKeyFile on unencrypted dir succeeded, want error")
		}
	})
}
