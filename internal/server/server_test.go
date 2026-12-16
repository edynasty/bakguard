package server_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
