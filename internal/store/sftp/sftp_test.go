package sftpstore_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/edynasty/bakguard/internal/store"
	sftpstore "github.com/edynasty/bakguard/internal/store/sftp"
	"github.com/edynasty/bakguard/internal/store/storetest"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type testSFTPServer struct {
	addr       string
	hostPubKey ssh.PublicKey
	listener   net.Listener
	wg         sync.WaitGroup
	mu         sync.Mutex
	conns      map[net.Conn]struct{}
}

func startTestSFTPServer(t *testing.T, rootDir string, allowedClientKey ssh.PublicKey) *testSFTPServer {
	t.Helper()

	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatalf("new host signer: %v", err)
	}

	srvCfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(key.Marshal(), allowedClientKey.Marshal()) {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("unauthorized public key")
		},
	}
	srvCfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}

	srv := &testSFTPServer{
		addr:       ln.Addr().String(),
		hostPubKey: hostSigner.PublicKey(),
		listener:   ln,
		conns:      make(map[net.Conn]struct{}),
	}

	srv.wg.Add(1)
	go func() {
		defer srv.wg.Done()
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			srv.mu.Lock()
			srv.conns[conn] = struct{}{}
			srv.mu.Unlock()
			srv.wg.Add(1)
			go func(nc net.Conn) {
				defer srv.wg.Done()
				defer func() {
					srv.mu.Lock()
					delete(srv.conns, nc)
					srv.mu.Unlock()
				}()
				serveSSHConn(nc, srvCfg, rootDir)
			}(conn)
		}
	}()

	t.Cleanup(func() {
		_ = ln.Close()
		srv.dropActiveConns()
		srv.wg.Wait()
	})
	return srv
}

func (s *testSFTPServer) dropActiveConns() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		_ = c.Close()
	}
}

func serveSSHConn(nc net.Conn, cfg *ssh.ServerConfig, rootDir string) {
	defer nc.Close()
	_, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)

	for newCh := range chans {
		if newCh.ChannelType() != "session" {
			_ = newCh.Reject(ssh.UnknownChannelType, "unknown channel type")
			continue
		}
		ch, requests, acceptErr := newCh.Accept()
		if acceptErr != nil {
			continue
		}
		go serveSFTPSession(ch, requests, rootDir)
	}
}

func serveSFTPSession(ch ssh.Channel, reqs <-chan *ssh.Request, rootDir string) {
	defer ch.Close()
	for req := range reqs {
		if req.Type == "subsystem" && len(req.Payload) >= 4 {
			nameLen := binary.BigEndian.Uint32(req.Payload[:4])
			if int(nameLen)+4 <= len(req.Payload) && string(req.Payload[4:4+nameLen]) == "sftp" {
				if req.WantReply {
					_ = req.Reply(true, nil)
				}
				server, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(rootDir))
				if err != nil {
					return
				}
				if serveErr := server.Serve(); serveErr != nil && !errors.Is(serveErr, io.EOF) {
					_ = server.Close()
					return
				}
				_ = server.Close()
				return
			}
		}
		if req.WantReply {
			_ = req.Reply(false, nil)
		}
	}
}

func generateTestClientKey(t *testing.T, dir string) (string, ssh.PublicKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client key: %v", err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("ssh public key: %v", err)
	}
	pemBlock, err := ssh.MarshalPrivateKey(priv, "test-client")
	if err != nil {
		t.Fatalf("marshal private key: %v", err)
	}
	keyPath := filepath.Join(dir, "id_ed25519")
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(pemBlock), 0o600); err != nil {
		t.Fatalf("write private key: %v", err)
	}
	return keyPath, sshPub
}

func splitHostPort(t *testing.T, addr string) (string, int) {
	t.Helper()
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("Atoi(%q): %v", portStr, err)
	}
	return host, port
}

func TestSFTPStoreContract(t *testing.T) {
	rootDir := t.TempDir()
	keyDir := t.TempDir()
	keyPath, clientPub := generateTestClientKey(t, keyDir)

	srv := startTestSFTPServer(t, rootDir, clientPub)
	host, port := splitHostPort(t, srv.addr)

	knownHostsPath := filepath.Join(keyDir, "known_hosts")
	line := knownhosts.Line([]string{srv.addr}, srv.hostPubKey)
	if err := os.WriteFile(knownHostsPath, []byte(line+"\n"), 0o600); err != nil {
		t.Fatalf("write known_hosts: %v", err)
	}

	s, err := sftpstore.New(sftpstore.Config{
		Name:           "nas-sftp",
		Host:           host,
		Port:           port,
		User:           "backup",
		KeyPath:        keyPath,
		KnownHostsPath: knownHostsPath,
		RootPath:       rootDir,
	})
	if err != nil {
		t.Fatalf("sftpstore.New() error = %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	if s.Type() != "sftp" {
		t.Fatalf("Type() = %q, want %q", s.Type(), "sftp")
	}

	storetest.RunContract(t, s)

	// Ensure temporary files are filtered from List output.
	tmpArtifact := filepath.Join(rootDir, "manifests", ".bakguard-tmp-orphan")
	if err := os.MkdirAll(filepath.Dir(tmpArtifact), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(tmpArtifact, []byte("partial"), 0o600); err != nil {
		t.Fatalf("write temp artifact: %v", err)
	}
	objs, err := s.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	for _, obj := range objs {
		if obj.Key == "manifests/.bakguard-tmp-orphan" {
			t.Fatalf("List() leaked temporary file %q", obj.Key)
		}
	}
}

func TestSFTPStoreHostKeyMismatchAndInsecureOption(t *testing.T) {
	rootDir := t.TempDir()
	keyDir := t.TempDir()
	keyPath, clientPub := generateTestClientKey(t, keyDir)
	srv := startTestSFTPServer(t, rootDir, clientPub)
	host, port := splitHostPort(t, srv.addr)

	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate decoy key: %v", err)
	}
	otherSSHPub, err := ssh.NewPublicKey(otherPub)
	if err != nil {
		t.Fatalf("decoy ssh pubkey: %v", err)
	}

	badKnownHosts := filepath.Join(keyDir, "known_hosts_bad")
	line := knownhosts.Line([]string{srv.addr}, otherSSHPub)
	if err := os.WriteFile(badKnownHosts, []byte(line+"\n"), 0o600); err != nil {
		t.Fatalf("write bad known_hosts: %v", err)
	}

	strictStore, err := sftpstore.New(sftpstore.Config{
		Name:           "strict-sftp",
		Host:           host,
		Port:           port,
		User:           "backup",
		KeyPath:        keyPath,
		KnownHostsPath: badKnownHosts,
		RootPath:       rootDir,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer func() { _ = strictStore.Close() }()

	if err := strictStore.Ping(context.Background()); err == nil {
		t.Fatal("Ping() succeeded with mismatched host key, want error")
	}

	insecureStore, err := sftpstore.New(sftpstore.Config{
		Name:                  "insecure-sftp",
		Host:                  host,
		Port:                  port,
		User:                  "backup",
		KeyPath:               keyPath,
		InsecureIgnoreHostKey: true,
		RootPath:              ".",
	})
	if err != nil {
		t.Fatalf("New(insecure) error = %v", err)
	}
	defer func() { _ = insecureStore.Close() }()

	ctx := context.Background()
	if err := insecureStore.Ping(ctx); err != nil {
		t.Fatalf("Ping(insecure) error = %v", err)
	}
	if err := insecureStore.Put(ctx, "rel/object.txt", bytes.NewReader([]byte("ok")), 2); err != nil {
		t.Fatalf("Put(relative root) error = %v", err)
	}
	if _, ok := any(insecureStore).(store.AtomicLocker); !ok {
		t.Fatal("sftpstore.Store must implement store.AtomicLocker")
	}

	// Dropping the active SSH connection resets the cached SFTP client cleanly so
	// subsequent calls reconnect and succeed.
	srv.dropActiveConns()
	var statErr error
	for range 5 {
		if _, statErr = insecureStore.Stat(ctx, "rel/object.txt"); statErr != nil {
			break
		}
		srv.dropActiveConns()
	}
	if err := insecureStore.Ping(ctx); err != nil {
		t.Fatalf("Ping() after reconnect error = %v", err)
	}
	info, err := insecureStore.Stat(ctx, "rel/object.txt")
	if err != nil {
		t.Fatalf("Stat() after reconnect error = %v", err)
	}
	if info.Size != 2 {
		t.Fatalf("Stat().Size after reconnect = %d, want 2", info.Size)
	}
}
