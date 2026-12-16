package server_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/crypto"
	"github.com/edynasty/bakguard/internal/server"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/local"
)

func TestServerCloudOffloadEnforcesEncryption(t *testing.T) {
	ctx := context.Background()

	t.Run("RejectsUnencryptedTargetConfig", func(t *testing.T) {
		dataDir := t.TempDir()
		targetDir := t.TempDir()

		srv, err := server.New(server.Config{
			DataDir: dataDir,
			Offload: []server.OffloadTarget{
				{
					Name: "plain-cloud",
					Remote: config.RemoteConfig{
						Name:    "plain-cloud",
						Type:    "local",
						Path:    targetDir,
						Encrypt: false,
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("server.New: %v", err)
		}
		defer func() { _ = srv.Close() }()

		summary, err := srv.RunOffloadOnce(ctx)
		if err == nil {
			t.Fatal("expected RunOffloadOnce to reject unencrypted offload target, got nil error")
		}
		if !strings.Contains(strings.ToLower(err.Error()), "encrypt") {
			t.Fatalf("expected encryption error message, got: %v", err)
		}
		if summary == nil || len(summary.Targets) != 1 || summary.Targets[0].Error == "" {
			t.Fatalf("expected target error recorded in summary, got: %+v", summary)
		}

		entries, readErr := os.ReadDir(targetDir)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(entries) != 0 {
			t.Fatalf("unencrypted target dir must remain untouched, found %d entries", len(entries))
		}
	})

	t.Run("RejectsAlreadyInitializedUnencryptedTargetRepo", func(t *testing.T) {
		dataDir := t.TempDir()
		targetDir := t.TempDir()

		targetStore, err := local.New("plain-existing", "local", targetDir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cas.InitRepo(ctx, targetStore, cas.InitOptions{Encrypt: false}); err != nil {
			t.Fatal(err)
		}

		dek, _, err := crypto.GenerateDEK()
		if err != nil {
			t.Fatal(err)
		}
		keyPath := filepath.Join(t.TempDir(), "cloud.key")
		if err := crypto.SaveKeyFile(keyPath, dek); err != nil {
			t.Fatal(err)
		}

		srv, err := server.New(server.Config{
			DataDir: dataDir,
			Offload: []server.OffloadTarget{
				{
					Name: "target-plain-repo",
					Remote: config.RemoteConfig{
						Name:    "target-plain-repo",
						Type:    "local",
						Path:    targetDir,
						Encrypt: true,
						KeyFile: keyPath,
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("server.New: %v", err)
		}
		defer func() { _ = srv.Close() }()

		if _, err := srv.RunOffloadOnce(ctx); err == nil {
			t.Fatal("expected RunOffloadOnce to reject existing unencrypted target repo")
		}
	})

	t.Run("RejectsEncryptWithoutKeyMaterial", func(t *testing.T) {
		dataDir := t.TempDir()
		targetDir := t.TempDir()

		srv, err := server.New(server.Config{
			DataDir: dataDir,
			Offload: []server.OffloadTarget{
				{
					Name: "missing-key",
					Remote: config.RemoteConfig{
						Name:    "missing-key",
						Type:    "local",
						Path:    targetDir,
						Encrypt: true,
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("server.New: %v", err)
		}
		defer func() { _ = srv.Close() }()

		if _, err := srv.RunOffloadOnce(ctx); err == nil {
			t.Fatal("expected RunOffloadOnce to reject Encrypt:true without keyfile or passphrase_env")
		}
	})

	t.Run("EncryptedPushAndAdditiveRepeatRuns", func(t *testing.T) {
		atRestDEK, _, err := crypto.GenerateDEK()
		if err != nil {
			t.Fatal(err)
		}
		atRestKey := filepath.Join(t.TempDir(), "at-rest.key")
		if err := crypto.SaveKeyFile(atRestKey, atRestDEK); err != nil {
			t.Fatal(err)
		}

		cloudDEK, cloudKeyID, err := crypto.GenerateDEK()
		if err != nil {
			t.Fatal(err)
		}
		cloudKey := filepath.Join(t.TempDir(), "cloud.key")
		if err := crypto.SaveKeyFile(cloudKey, cloudDEK); err != nil {
			t.Fatal(err)
		}

		dataDir := t.TempDir()
		targetDir := t.TempDir()
		var logBuf bytes.Buffer

		srv, err := server.New(server.Config{
			DataDir:       dataDir,
			AtRestKeyFile: atRestKey,
			LogOutput:     &logBuf,
			Offload: []server.OffloadTarget{
				{
					Name: "dr-cloud",
					Remote: config.RemoteConfig{
						Name:    "dr-cloud",
						Type:    "local",
						Path:    targetDir,
						Encrypt: true,
						KeyFile: cloudKey,
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("server.New: %v", err)
		}
		defer func() { _ = srv.Close() }()

		srcDir := t.TempDir()
		secretPayload := "API_KEY=super-secret-offload-value-12345\n"
		envFile := filepath.Join(srcDir, ".env")
		appFile := filepath.Join(srcDir, "app.conf")
		if err := os.WriteFile(envFile, []byte(secretPayload), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(appFile, []byte("listen=8080\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		eng := &snapshot.Engine{Repo: srv.Repo(), Catalog: srv.Catalog(), HostID: "host-aio"}
		snap1, err := eng.Save(ctx, snapshot.SaveOptions{Path: envFile, Reason: "sensitive env"})
		if err != nil {
			t.Fatal(err)
		}
		snap2, err := eng.Save(ctx, snapshot.SaveOptions{Path: appFile, Reason: "app conf"})
		if err != nil {
			t.Fatal(err)
		}

		summary1, err := srv.RunOffloadOnce(ctx)
		if err != nil {
			t.Fatalf("first RunOffloadOnce: %v", err)
		}
		if len(summary1.Targets) != 1 {
			t.Fatalf("Targets len = %d, want 1", len(summary1.Targets))
		}
		res1 := summary1.Targets[0]
		if res1.Error != "" || len(res1.ManifestsSynced) != 2 || res1.BlobsTransferred != 2 {
			t.Fatalf("unexpected first offload result: %+v", res1)
		}

		// Verify target CAS repo is encrypted with cloudKeyID and decryptable with cloudDEK.
		cloudStore, err := local.New("dr-cloud", "local", targetDir)
		if err != nil {
			t.Fatal(err)
		}
		cloudCfg, err := cas.ReadRepoConfig(ctx, cloudStore)
		if err != nil {
			t.Fatalf("ReadRepoConfig on cloud target: %v", err)
		}
		if cloudCfg.Encryption.Mode != cas.EncryptionModeAES256GCM || cloudCfg.Encryption.KeyID != cloudKeyID {
			t.Fatalf("cloud repo encryption = %+v, want mode=%s key_id=%s", cloudCfg.Encryption, cas.EncryptionModeAES256GCM, cloudKeyID)
		}
		cloudRepo, err := cas.OpenRepo(ctx, cloudStore, cloudDEK)
		if err != nil {
			t.Fatalf("cas.OpenRepo(cloudDEK): %v", err)
		}
		gotM1, err := cloudRepo.GetManifest(ctx, snap1.HostID, snap1.SnapshotID)
		if err != nil {
			t.Fatalf("GetManifest snap1 from cloud: %v", err)
		}
		var gotEnv bytes.Buffer
		if err := cloudRepo.GetBlob(ctx, gotM1.Entries[0].SHA256, &gotEnv); err != nil {
			t.Fatalf("GetBlob snap1 from cloud: %v", err)
		}
		if gotEnv.String() != secretPayload {
			t.Fatalf("cloud decrypted blob = %q, want %q", gotEnv.String(), secretPayload)
		}

		// Verify raw disk bytes in cloud target never contain plaintext secret.
		blobKey, _ := cas.BlobKey(gotM1.Entries[0].SHA256)
		rawDiskBlob, err := os.ReadFile(filepath.Join(targetDir, filepath.FromSlash(blobKey)))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(rawDiskBlob, []byte("super-secret-offload-value")) {
			t.Fatal("plaintext secret leaked in cloud blob on disk")
		}

		// Repeat offload run must be additive and skip already-synced manifests/blobs.
		summary2, err := srv.RunOffloadOnce(ctx)
		if err != nil {
			t.Fatalf("second RunOffloadOnce: %v", err)
		}
		res2 := summary2.Targets[0]
		if len(res2.ManifestsSynced) != 0 || len(res2.ManifestsSkipped) != 2 || res2.BlobsTransferred != 0 || res2.BlobsDeduped != 2 {
			t.Fatalf("unexpected second (repeat) offload result: %+v", res2)
		}

		// Deleting snap2 on server must NOT delete snap2 from cloud target on next offload!
		if err := srv.Repo().DeleteManifest(ctx, snap2.HostID, snap2.SnapshotID); err != nil {
			t.Fatal(err)
		}
		if _, err := srv.Reindex(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := srv.RunOffloadOnce(ctx); err != nil {
			t.Fatalf("third RunOffloadOnce after server delete: %v", err)
		}
		if _, err := cloudRepo.GetManifest(ctx, snap2.HostID, snap2.SnapshotID); err != nil {
			t.Fatalf("cloud manifest snap2 was deleted, expected additive retention: %v", err)
		}

		// Verify summary & logs never contain DEK material.
		rawSum, _ := json.Marshal(summary1)
		combinedOut := string(rawSum) + logBuf.String()
		for _, secret := range []string{
			hex.EncodeToString(cloudDEK),
			base64.StdEncoding.EncodeToString(cloudDEK),
			hex.EncodeToString(atRestDEK),
			base64.StdEncoding.EncodeToString(atRestDEK),
		} {
			if strings.Contains(combinedOut, secret) {
				t.Fatalf("offload summary/log leaked DEK %q", secret)
			}
		}
	})

	t.Run("PassphraseTargetAndSecretRedaction", func(t *testing.T) {
		const passSecret = "offload-passphrase-never-leak-999"
		t.Setenv("TEST_OFFLOAD_PASS", passSecret)

		dataDir := t.TempDir()
		targetDir := t.TempDir()
		var logBuf bytes.Buffer

		srv, err := server.New(server.Config{
			DataDir:   dataDir,
			LogOutput: &logBuf,
			OffloadStoreBuilder: func(_ context.Context, r config.RemoteConfig) (store.Store, error) {
				return local.New(r.Name, "local", r.Path)
			},
			Offload: []server.OffloadTarget{
				{
					Name: "pass-target",
					Remote: config.RemoteConfig{
						Name:          "pass-target",
						Type:          "s3",
						Path:          targetDir,
						Endpoint:      "https://user:url-pass-never-leak@s3.example.com",
						ClientSecret:  "client-secret-never-leak",
						Encrypt:       true,
						PassphraseEnv: "TEST_OFFLOAD_PASS",
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("server.New: %v", err)
		}
		defer func() { _ = srv.Close() }()

		srcFile := filepath.Join(t.TempDir(), "notes.md")
		if err := os.WriteFile(srcFile, []byte("# notes\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		eng := &snapshot.Engine{Repo: srv.Repo(), Catalog: srv.Catalog(), HostID: "host-pass"}
		if _, err := eng.Save(ctx, snapshot.SaveOptions{Path: srcFile, Reason: "pass test"}); err != nil {
			t.Fatal(err)
		}

		sum, err := srv.RunOffloadOnce(ctx)
		if err != nil {
			t.Fatalf("RunOffloadOnce passphrase target: %v", err)
		}
		if len(sum.Targets) != 1 || len(sum.Targets[0].ManifestsSynced) != 1 {
			t.Fatalf("unexpected summary: %+v", sum)
		}

		// Verify target repo can be opened with passphrase.
		st, _ := local.New("pass-target", "local", targetDir)
		repo, err := cas.OpenRepoWithPassphrase(ctx, st, passSecret)
		if err != nil || !repo.Encrypted() {
			t.Fatalf("OpenRepoWithPassphrase failed: repo=%v err=%v", repo, err)
		}

		rawSum, _ := json.Marshal(sum)
		combined := string(rawSum) + logBuf.String()
		for _, forbidden := range []string{passSecret, "url-pass-never-leak", "client-secret-never-leak"} {
			if strings.Contains(combined, forbidden) {
				t.Fatalf("summary/logs leaked secret %q", forbidden)
			}
		}
	})

	t.Run("OpaqueRelayMode", func(t *testing.T) {
		clientDEK, _, err := crypto.GenerateDEK()
		if err != nil {
			t.Fatal(err)
		}
		otherDEK, _, err := crypto.GenerateDEK()
		if err != nil {
			t.Fatal(err)
		}

		aioDir := t.TempDir()
		aioStore, err := local.New("aio", "local", aioDir)
		if err != nil {
			t.Fatal(err)
		}
		aioRepo, err := cas.InitRepo(ctx, aioStore, cas.InitOptions{Encrypt: true, DEK: clientDEK})
		if err != nil {
			t.Fatal(err)
		}
		srcFile := filepath.Join(t.TempDir(), "secret.env")
		if err := os.WriteFile(srcFile, []byte("SECRET=opaque\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		eng := &snapshot.Engine{Repo: aioRepo, HostID: "mac-opaque"}
		snap, err := eng.Save(ctx, snapshot.SaveOptions{Path: srcFile, Reason: "opaque relay test"})
		if err != nil {
			t.Fatal(err)
		}

		sameKeyDir := t.TempDir()
		sameKeyStore, _ := local.New("same-key", "local", sameKeyDir)
		if _, err := cas.InitRepo(ctx, sameKeyStore, cas.InitOptions{Encrypt: true, DEK: clientDEK}); err != nil {
			t.Fatal(err)
		}

		diffKeyDir := t.TempDir()
		diffKeyStore, _ := local.New("diff-key", "local", diffKeyDir)
		if _, err := cas.InitRepo(ctx, diffKeyStore, cas.InitOptions{Encrypt: true, DEK: otherDEK}); err != nil {
			t.Fatal(err)
		}

		srv, err := server.New(server.Config{
			DataDir: aioDir, // No RepoKeyFile -> opaque-relay mode
			Offload: []server.OffloadTarget{
				{
					Name: "same-key-cloud",
					Remote: config.RemoteConfig{
						Name:    "same-key-cloud",
						Type:    "local",
						Path:    sameKeyDir,
						Encrypt: true,
					},
				},
				{
					Name: "diff-key-cloud",
					Remote: config.RemoteConfig{
						Name:    "diff-key-cloud",
						Type:    "local",
						Path:    diffKeyDir,
						Encrypt: true,
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("server.New opaque-relay: %v", err)
		}
		defer func() { _ = srv.Close() }()
		if srv.Indexed() {
			t.Fatal("expected opaque-relay server (Indexed() == false)")
		}

		sum, err := srv.RunOffloadOnce(ctx)
		if err != nil {
			t.Fatalf("opaque-relay RunOffloadOnce: %v", err)
		}
		if len(sum.Targets) != 2 {
			t.Fatalf("Targets len = %d, want 2", len(sum.Targets))
		}
		if sum.Targets[0].Mode != "opaque-relay" || len(sum.Targets[0].ManifestsSynced) != 1 || sum.Targets[0].BlobsTransferred != 1 {
			t.Fatalf("same-key opaque-relay target unexpected: %+v", sum.Targets[0])
		}
		if !sum.Targets[1].Skipped || sum.Targets[1].Message == "" {
			t.Fatalf("diff-key opaque-relay target should be skipped with message: %+v", sum.Targets[1])
		}

		// Verify client can decrypt manifest and blob from sameKeyDir.
		sameRepo, err := cas.OpenRepo(ctx, sameKeyStore, clientDEK)
		if err != nil {
			t.Fatal(err)
		}
		gotM, err := sameRepo.GetManifest(ctx, snap.HostID, snap.SnapshotID)
		if err != nil {
			t.Fatalf("GetManifest from opaque offloaded target: %v", err)
		}
		var buf bytes.Buffer
		if err := sameRepo.GetBlob(ctx, gotM.Entries[0].SHA256, &buf); err != nil {
			t.Fatalf("GetBlob from opaque offloaded target: %v", err)
		}
		if buf.String() != "SECRET=opaque\n" {
			t.Fatalf("opaque offloaded plaintext = %q", buf.String())
		}
	})

	t.Run("StartOffloadLoopIntervalAndCleanShutdown", func(t *testing.T) {
		dek, _, err := crypto.GenerateDEK()
		if err != nil {
			t.Fatal(err)
		}
		keyPath := filepath.Join(t.TempDir(), "cloud.key")
		if err := crypto.SaveKeyFile(keyPath, dek); err != nil {
			t.Fatal(err)
		}

		dataDir := t.TempDir()
		fastDir := t.TempDir()
		slowDir := t.TempDir()

		var fastCalls atomic.Int32
		var slowCalls atomic.Int32
		var mu sync.Mutex
		var logBuf bytes.Buffer

		srv, err := server.New(server.Config{
			DataDir:   dataDir,
			LogOutput: &logBuf,
			OffloadStoreBuilder: func(_ context.Context, r config.RemoteConfig) (store.Store, error) {
				mu.Lock()
				defer mu.Unlock()
				if r.Name == "fast" {
					fastCalls.Add(1)
				} else if r.Name == "slow" {
					slowCalls.Add(1)
				}
				return local.New(r.Name, "local", r.Path)
			},
			Offload: []server.OffloadTarget{
				{
					Name:     "fast",
					Interval: "25ms",
					Remote: config.RemoteConfig{
						Name:    "fast",
						Type:    "local",
						Path:    fastDir,
						Encrypt: true,
						KeyFile: keyPath,
					},
				},
				{
					Name:     "slow",
					Interval: "1h",
					Remote: config.RemoteConfig{
						Name:    "slow",
						Type:    "local",
						Path:    slowDir,
						Encrypt: true,
						KeyFile: keyPath,
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("server.New: %v", err)
		}
		defer func() { _ = srv.Close() }()

		srcFile := filepath.Join(t.TempDir(), "data.txt")
		if err := os.WriteFile(srcFile, []byte("loop data\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		eng := &snapshot.Engine{Repo: srv.Repo(), Catalog: srv.Catalog(), HostID: "loop-host"}
		if _, err := eng.Save(ctx, snapshot.SaveOptions{Path: srcFile, Reason: "loop test"}); err != nil {
			t.Fatal(err)
		}

		baseGoroutines := runtime.NumGoroutine()
		loopCtx, cancel := context.WithCancel(ctx)
		srv.StartOffloadLoop(loopCtx)

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if fastCalls.Load() >= 2 {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if fastCalls.Load() < 2 {
			cancel()
			t.Fatalf("expected fast offload target to run at least twice, got %d", fastCalls.Load())
		}
		if slowCalls.Load() != 0 {
			cancel()
			t.Fatalf("expected slow (1h) offload target not to run during short test, got %d", slowCalls.Load())
		}

		cancel()
		if err := srv.Close(); err != nil {
			t.Fatalf("srv.Close: %v", err)
		}

		callsAtCancel := fastCalls.Load()
		time.Sleep(80 * time.Millisecond)
		if after := fastCalls.Load(); after != callsAtCancel {
			t.Fatalf("offload loop continued after cancel: before=%d after=%d", callsAtCancel, after)
		}

		// Wait briefly for runtime goroutines to settle and verify no goroutine leak.
		leaked := true
		for i := 0; i < 30; i++ {
			if runtime.NumGoroutine() <= baseGoroutines+1 {
				leaked = false
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if leaked {
			t.Fatalf("goroutine leak suspected: baseline=%d current=%d", baseGoroutines, runtime.NumGoroutine())
		}
	})
}
