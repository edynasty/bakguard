package serverclient_test

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
}
