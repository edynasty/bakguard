package serverclient_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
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
	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/local"
	"github.com/edynasty/bakguard/internal/store/serverclient"
	"github.com/edynasty/bakguard/internal/store/storetest"
	"github.com/edynasty/bakguard/internal/syncer"
)

func TestServerClientContractAndSearch(t *testing.T) {
	ctx := context.Background()

	rwTok, rwHash, err := server.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	t.Run("StoreContract", func(t *testing.T) {
		srv, err := server.New(server.Config{
			DataDir: t.TempDir(),
			Tokens: []server.TokenRule{
				{Name: "rw", TokenHash: rwHash, Scopes: []string{"read", "write"}},
			},
		})
		if err != nil {
			t.Fatalf("server.New: %v", err)
		}
		defer func() { _ = srv.Close() }()

		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()

		client, err := serverclient.New(serverclient.Config{
			Name:        "aio-server",
			Endpoint:    ts.URL,
			BearerToken: rwTok,
			Prefix:      "contract-ns",
			HTTPClient:  ts.Client(),
		})
		if err != nil {
			t.Fatalf("serverclient.New: %v", err)
		}
		if client.Type() != "server" {
			t.Fatalf("Type() = %q, want %q", client.Type(), "server")
		}
		if _, isLocker := any(client).(store.AtomicLocker); isLocker {
			t.Fatal("serverclient.Client must not implement store.AtomicLocker")
		}

		storetest.RunContract(t, client)
	})

	t.Run("CrossMachinePushAndSearch", func(t *testing.T) {
		srv, err := server.New(server.Config{
			DataDir: t.TempDir(),
			Tokens: []server.TokenRule{
				{Name: "rw", TokenHash: rwHash, Scopes: []string{"read", "write"}},
			},
		})
		if err != nil {
			t.Fatalf("server.New: %v", err)
		}
		defer func() { _ = srv.Close() }()

		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()

		// Machine A creates a local snapshot (including sensitive .env) and pushes to server.
		localStoreA, err := local.New("local-a", "local", t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		localRepoA, err := cas.InitRepo(ctx, localStoreA, cas.InitOptions{Encrypt: false})
		if err != nil {
			t.Fatal(err)
		}
		catA, err := catalog.Open(filepath.Join(t.TempDir(), "catalog-a.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = catA.Close() }()

		workDirA := t.TempDir()
		envPath := filepath.Join(workDirA, ".env")
		if err := os.WriteFile(envPath, []byte("TOKEN=topsecret\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		engA := &snapshot.Engine{Repo: localRepoA, Catalog: catA, HostID: "machine-a"}
		snapA, err := engA.Save(ctx, snapshot.SaveOptions{
			Path:   envPath,
			Reason: "before rotating production webhook secret",
			Actor:  "agent:antigravity",
			Tags:   []string{"prod", "webhook"},
		})
		if err != nil {
			t.Fatalf("Engine.Save: %v", err)
		}

		clientA, err := serverclient.New(serverclient.Config{
			Name:        "aio-a",
			Endpoint:    ts.URL,
			BearerToken: rwTok,
			HTTPClient:  ts.Client(),
		})
		if err != nil {
			t.Fatal(err)
		}
		serverRepoA, err := cas.OpenRepo(ctx, clientA, nil)
		if err != nil {
			t.Fatalf("cas.OpenRepo(serverclient): %v", err)
		}

		report, err := syncer.Push(ctx, localRepoA, catA, serverRepoA, config.RemoteConfig{
			Name:         "aio-a",
			Type:         "server",
			TrustPrivate: true,
		}, syncer.PushOptions{})
		if err != nil {
			t.Fatalf("syncer.Push to server: %v", err)
		}
		if len(report.ManifestsSynced) != 1 || report.ManifestsSynced[0] != snapA.SnapshotID {
			t.Fatalf("unexpected sync report: %+v", report)
		}

		// Machine B searches snapshots across machines via SearchSnapshots.
		clientB, err := serverclient.New(serverclient.Config{
			Name:        "aio-b",
			Endpoint:    ts.URL,
			BearerToken: rwTok,
			HTTPClient:  ts.Client(),
		})
		if err != nil {
			t.Fatal(err)
		}

		results, err := clientB.SearchSnapshots(ctx, catalog.FindQuery{
			Query:  "webhook",
			HostID: "machine-a",
			Tag:    "prod",
		})
		if err != nil {
			t.Fatalf("SearchSnapshots: %v", err)
		}
		if len(results) != 1 || results[0].SnapshotID != snapA.SnapshotID {
			t.Fatalf("SearchSnapshots = %+v, want %s", results, snapA.SnapshotID)
		}

		// Error redaction: bad Bearer token must never leak into returned errors.
		badSecret := "bkg_super_secret_leaked_token_check"
		badClient, err := serverclient.New(serverclient.Config{
			Name:        "aio-bad",
			Endpoint:    ts.URL,
			BearerToken: badSecret,
			HTTPClient:  ts.Client(),
		})
		if err != nil {
			t.Fatal(err)
		}
		err = badClient.Ping(ctx)
		if err == nil {
			t.Fatal("expected Ping with invalid token to fail")
		}
		if strings.Contains(err.Error(), badSecret) {
			t.Fatalf("error leaked bearer token: %v", err)
		}

		// GetSnapshot and Stats return expected metadata.
		gotSnap, err := clientB.GetSnapshot(ctx, snapA.SnapshotID)
		if err != nil {
			t.Fatalf("GetSnapshot: %v", err)
		}
		if gotSnap.SnapshotID != snapA.SnapshotID || gotSnap.HostID != "machine-a" {
			t.Fatalf("GetSnapshot mismatch: %+v", gotSnap)
		}
		stats, err := clientB.Stats(ctx)
		if err != nil {
			t.Fatalf("Stats: %v", err)
		}
		if !stats.Indexed || stats.SnapshotCount != 1 || stats.UniqueBlobCount != 1 {
			t.Fatalf("unexpected Stats: %+v", stats)
		}
	})

	t.Run("StoreContractWithPrefix", func(t *testing.T) {
		srv, err := server.New(server.Config{
			DataDir: t.TempDir(),
			Tokens: []server.TokenRule{
				{Name: "rw", TokenHash: rwHash, Scopes: []string{"read", "write"}},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()

		client, err := serverclient.New(serverclient.Config{
			Name:        "prefixed-server",
			Endpoint:    ts.URL,
			BearerToken: rwTok,
			Prefix:      "tenant-1",
			HTTPClient:  ts.Client(),
		})
		if err != nil {
			t.Fatal(err)
		}
		storetest.RunContract(t, client)
	})

	t.Run("Mode2AtRestPushAndPull", func(t *testing.T) {
		dek, _, err := crypto.GenerateDEK()
		if err != nil {
			t.Fatal(err)
		}
		keyPath := filepath.Join(t.TempDir(), "at-rest.key")
		if err := crypto.SaveKeyFile(keyPath, dek); err != nil {
			t.Fatal(err)
		}

		srv, err := server.New(server.Config{
			DataDir:       t.TempDir(),
			AtRestKeyFile: keyPath,
			Tokens: []server.TokenRule{
				{Name: "rw", TokenHash: rwHash, Scopes: []string{"read", "write"}},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()

		// Machine A pushes to Mode 2 server with at_rest_keyfile.
		localStoreA, err := local.New("local-a", "local", t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		localRepoA, err := cas.InitRepo(ctx, localStoreA, cas.InitOptions{Encrypt: false})
		if err != nil {
			t.Fatal(err)
		}
		workA := t.TempDir()
		if err := os.WriteFile(filepath.Join(workA, "config.yaml"), []byte("port: 9090\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		engA := &snapshot.Engine{Repo: localRepoA, HostID: "host-a"}
		snap, err := engA.Save(ctx, snapshot.SaveOptions{
			Path:   filepath.Join(workA, "config.yaml"),
			Reason: "mode 2 push pull roundtrip",
		})
		if err != nil {
			t.Fatal(err)
		}

		client, err := serverclient.New(serverclient.Config{
			Name:        "aio-atrest",
			Endpoint:    ts.URL,
			BearerToken: rwTok,
			HTTPClient:  ts.Client(),
		})
		if err != nil {
			t.Fatal(err)
		}
		srvRepo, err := cas.OpenRepo(ctx, client, nil)
		if err != nil {
			t.Fatalf("OpenRepo Mode 2 at-rest: %v", err)
		}
		if _, err := syncer.Push(ctx, localRepoA, nil, srvRepo, config.RemoteConfig{Name: "aio-atrest", Type: "server", TrustPrivate: true}, syncer.PushOptions{}); err != nil {
			t.Fatalf("syncer.Push: %v", err)
		}

		// Machine B pulls from Mode 2 server with at_rest_keyfile and verifies blob via CopyRawBlob path.
		localStoreB, err := local.New("local-b", "local", t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		localRepoB, err := cas.InitRepo(ctx, localStoreB, cas.InitOptions{Encrypt: false})
		if err != nil {
			t.Fatal(err)
		}
		pullRep, err := syncer.Pull(ctx, localRepoB, nil, srvRepo, config.RemoteConfig{Name: "aio-atrest", Type: "server"}, syncer.PullOptions{})
		if err != nil {
			t.Fatalf("syncer.Pull: %v", err)
		}
		if len(pullRep.ManifestsSynced) != 1 || pullRep.ManifestsSynced[0] != snap.SnapshotID {
			t.Fatalf("unexpected pull report: %+v", pullRep)
		}
		engB := &snapshot.Engine{Repo: localRepoB, HostID: "host-b"}
		ver, err := engB.Verify(ctx, snap.SnapshotID)
		if err != nil || ver.FailedSnapshots != 0 {
			t.Fatalf("Verify pulled snapshot failed: %v (%+v)", err, ver)
		}
	})

	t.Run("SpecialCharactersNoDoubleEscape", func(t *testing.T) {
		srv, err := server.New(server.Config{
			DataDir: t.TempDir(),
			Tokens: []server.TokenRule{
				{Name: "rw", TokenHash: rwHash, Scopes: []string{"read", "write"}},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()

		client, err := serverclient.New(serverclient.Config{
			Name:        "escape-check",
			Endpoint:    ts.URL,
			BearerToken: rwTok,
			HTTPClient:  ts.Client(),
		})
		if err != nil {
			t.Fatal(err)
		}

		specialKey := "notes/100% draft #1?.txt"
		payload := []byte("special key content")
		if err := client.Put(ctx, specialKey, bytes.NewReader(payload), int64(len(payload))); err != nil {
			t.Fatalf("Put specialKey: %v", err)
		}
		rc, err := client.Get(ctx, specialKey)
		if err != nil {
			t.Fatalf("Get specialKey: %v", err)
		}
		got, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("Get specialKey = %q (err=%v), want %q", got, err, payload)
		}
		info, err := client.Stat(ctx, specialKey)
		if err != nil || info.Key != specialKey {
			t.Fatalf("Stat specialKey = %+v (err=%v)", info, err)
		}
		listed, err := client.List(ctx, "notes/")
		if err != nil || len(listed) != 1 || listed[0].Key != specialKey {
			t.Fatalf("List specialKey = %+v (err=%v)", listed, err)
		}
		if err := client.Delete(ctx, specialKey); err != nil {
			t.Fatalf("Delete specialKey: %v", err)
		}

		// Snapshot ID / host with spaces, %, # via manifests & GetSnapshot.
		snapID := "snap 100%#tag"
		hostID := "host 100%#a"
		m := cas.ManifestV1{
			SchemaVersion:  1,
			SnapshotID:     snapID,
			CreatedAt:      time.Now().UTC(),
			HostID:         hostID,
			SourcePath:     "/work/file",
			SourceType:     "file",
			RetentionClass: cas.RetentionWorking,
			ContentHash:    "sha256:" + strings.Repeat("c", 64),
			TotalSize:      5,
			FileCount:      1,
		}
		rawM, _ := json.Marshal(m)
		manKey, err := cas.ManifestKey(hostID, snapID)
		if err != nil {
			t.Fatalf("ManifestKey: %v", err)
		}
		if err := client.Put(ctx, manKey, bytes.NewReader(rawM), int64(len(rawM))); err != nil {
			t.Fatalf("Put special manifest: %v", err)
		}
		gotM, err := client.GetSnapshot(ctx, snapID)
		if err != nil || gotM.SnapshotID != snapID || gotM.HostID != hostID {
			t.Fatalf("GetSnapshot special = %+v (err=%v)", gotM, err)
		}
	})

	t.Run("HostPrefixScopedRepoSyncAndList", func(t *testing.T) {
		hostATok, hostAHash, err := server.GenerateToken()
		if err != nil {
			t.Fatal(err)
		}
		srv, err := server.New(server.Config{
			DataDir: t.TempDir(),
			Tokens: []server.TokenRule{
				{Name: "rw", TokenHash: rwHash, Scopes: []string{"read", "write"}},
				{Name: "host-a", TokenHash: hostAHash, Scopes: []string{"read", "write"}, HostPrefix: "host-a"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = srv.Close() }()
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()

		// Seed another host's snapshot & blob using unrestricted token.
		otherStore, _ := local.New("other", "local", t.TempDir())
		otherRepo, _ := cas.InitRepo(ctx, otherStore, cas.InitOptions{Encrypt: false})
		otherDir := t.TempDir()
		_ = os.WriteFile(filepath.Join(otherDir, "other.txt"), []byte("host-b secret"), 0o600)
		otherEng := &snapshot.Engine{Repo: otherRepo, HostID: "host-b-1"}
		if _, err := otherEng.Save(ctx, snapshot.SaveOptions{Path: filepath.Join(otherDir, "other.txt")}); err != nil {
			t.Fatal(err)
		}
		adminClient, err := serverclient.New(serverclient.Config{
			Name:        "admin-push",
			Endpoint:    ts.URL,
			BearerToken: rwTok,
			HTTPClient:  ts.Client(),
		})
		if err != nil {
			t.Fatal(err)
		}
		adminRepo, _ := cas.OpenRepo(ctx, adminClient, nil)
		if _, err := syncer.Push(ctx, otherRepo, nil, adminRepo, config.RemoteConfig{Name: "admin-push", Type: "server", TrustPrivate: true}, syncer.PushOptions{}); err != nil {
			t.Fatal(err)
		}

		// host-a client with empty Prefix runs OpenRepo, Push, ListManifestKeys, ListBlobKeys, List(""), List("repo.json"), and Pull.
		localStoreA, _ := local.New("local-a", "local", t.TempDir())
		localRepoA, _ := cas.InitRepo(ctx, localStoreA, cas.InitOptions{Encrypt: false})
		dirA := t.TempDir()
		_ = os.WriteFile(filepath.Join(dirA, "a.txt"), []byte("host-a data"), 0o600)
		engA := &snapshot.Engine{Repo: localRepoA, HostID: "host-a-1"}
		snapA, err := engA.Save(ctx, snapshot.SaveOptions{Path: filepath.Join(dirA, "a.txt"), Reason: "host-a sync"})
		if err != nil {
			t.Fatal(err)
		}

		clientA, err := serverclient.New(serverclient.Config{
			Name:        "host-a-client",
			Endpoint:    ts.URL,
			BearerToken: hostATok,
			HTTPClient:  ts.Client(),
		})
		if err != nil {
			t.Fatal(err)
		}
		srvRepoA, err := cas.OpenRepo(ctx, clientA, nil)
		if err != nil {
			t.Fatalf("OpenRepo(host_prefix): %v", err)
		}
		if _, err := syncer.Push(ctx, localRepoA, nil, srvRepoA, config.RemoteConfig{Name: "host-a-client", Type: "server", TrustPrivate: true}, syncer.PushOptions{}); err != nil {
			t.Fatalf("syncer.Push(host_prefix): %v", err)
		}

		mKeys, err := srvRepoA.ListManifestKeys(ctx)
		if err != nil {
			t.Fatalf("ListManifestKeys(host_prefix): %v", err)
		}
		if len(mKeys) != 1 {
			t.Fatalf("ListManifestKeys(host_prefix) = %+v, want 1 manifest", mKeys)
		}
		bKeys, err := srvRepoA.ListBlobKeys(ctx)
		if err != nil {
			t.Fatalf("ListBlobKeys(host_prefix): %v", err)
		}
		if len(bKeys) != 1 {
			t.Fatalf("ListBlobKeys(host_prefix) = %+v, want 1 blob", bKeys)
		}
		if _, err := clientA.List(ctx, "repo.json"); err != nil {
			t.Fatalf("List(repo.json, host_prefix): %v", err)
		}
		allObjs, err := clientA.List(ctx, "")
		if err != nil {
			t.Fatalf("List(\"\", host_prefix): %v", err)
		}
		if len(allObjs) != 3 { // repo.json + 1 blob + 1 manifest
			t.Fatalf("List(\"\", host_prefix) = %+v, want 3 objects", allObjs)
		}

		// Pull into a second local repo using host-a token.
		pullStore, _ := local.New("pull-a", "local", t.TempDir())
		pullRepo, _ := cas.InitRepo(ctx, pullStore, cas.InitOptions{Encrypt: false})
		pullRep, err := syncer.Pull(ctx, pullRepo, nil, srvRepoA, config.RemoteConfig{Name: "host-a-client", Type: "server"}, syncer.PullOptions{})
		if err != nil {
			t.Fatalf("syncer.Pull(host_prefix): %v", err)
		}
		if len(pullRep.ManifestsSynced) != 1 || pullRep.ManifestsSynced[0] != snapA.SnapshotID {
			t.Fatalf("unexpected pullRep: %+v", pullRep)
		}
	})
}
