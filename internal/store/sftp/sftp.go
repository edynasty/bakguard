package sftpstore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/bakguard/internal/store"
	"github.com/edynasty/bakguard/internal/store/local"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

const (
	defaultPort        = 22
	defaultDialTimeout = 30 * time.Second
	tempFilePrefix     = ".bakguard-tmp-"
	sshFxAlreadyExists = 11
)

// Config configures an SFTP-backed store.Store and store.AtomicLocker.
type Config struct {
	Name                  string
	Host                  string
	Port                  int
	User                  string
	KeyPath               string
	KnownHostsPath        string
	RootPath              string
	Passphrase            string
	AuthMethods           []ssh.AuthMethod
	HostKeyCallback       ssh.HostKeyCallback
	InsecureIgnoreHostKey bool
	Timeout               time.Duration
}

// Store implements store.Store and store.AtomicLocker over SSH/SFTP.
type Store struct {
	name        string
	host        string
	port        int
	user        string
	rootPath    string
	timeout     time.Duration
	authMethods []ssh.AuthMethod
	useAgent    bool
	hostKeyCB   ssh.HostKeyCallback

	mu         sync.Mutex
	sshClient  *ssh.Client
	sftpClient *sftp.Client
	closed     bool
}

// New validates cfg and constructs an SFTP Store.
func New(cfg Config) (*Store, error) {
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		return nil, fmt.Errorf("sftp store: name is required")
	}
	host := strings.TrimSpace(cfg.Host)
	if host == "" {
		return nil, fmt.Errorf("sftp store: host is required")
	}
	user := strings.TrimSpace(cfg.User)
	if user == "" {
		return nil, fmt.Errorf("sftp store: user is required")
	}

	port := cfg.Port
	if port <= 0 {
		port = defaultPort
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultDialTimeout
	}

	rootPath := strings.TrimSpace(cfg.RootPath)
	if rootPath == "" {
		rootPath = "."
	} else {
		rootPath = path.Clean(rootPath)
	}

	hostKeyCB, err := resolveHostKeyCallback(cfg)
	if err != nil {
		return nil, err
	}

	authMethods, useAgent, err := resolveAuthMethods(cfg)
	if err != nil {
		return nil, err
	}

	return &Store{
		name:        name,
		host:        host,
		port:        port,
		user:        user,
		rootPath:    rootPath,
		timeout:     timeout,
		authMethods: authMethods,
		useAgent:    useAgent,
		hostKeyCB:   hostKeyCB,
	}, nil
}

func resolveHostKeyCallback(cfg Config) (ssh.HostKeyCallback, error) {
	if cfg.HostKeyCallback != nil {
		return cfg.HostKeyCallback, nil
	}
	if cfg.InsecureIgnoreHostKey {
		return ssh.InsecureIgnoreHostKey(), nil
	}
	khPath := strings.TrimSpace(cfg.KnownHostsPath)
	if khPath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("sftp store: resolve home for known_hosts: %w", err)
		}
		khPath = filepath.Join(home, ".ssh", "known_hosts")
	} else {
		var err error
		khPath, err = expandHome(khPath)
		if err != nil {
			return nil, fmt.Errorf("sftp store: resolve known_hosts path: %w", err)
		}
	}
	cb, err := knownhosts.New(khPath)
	if err != nil {
		return nil, fmt.Errorf("sftp store: load known_hosts %q: %w", khPath, err)
	}
	return cb, nil
}

func resolveAuthMethods(cfg Config) ([]ssh.AuthMethod, bool, error) {
	if len(cfg.AuthMethods) > 0 {
		return slices.Clone(cfg.AuthMethods), false, nil
	}
	keyPath := strings.TrimSpace(cfg.KeyPath)
	if keyPath != "" {
		expanded, err := expandHome(keyPath)
		if err != nil {
			return nil, false, fmt.Errorf("sftp store: resolve key path: %w", err)
		}
		keyBytes, err := os.ReadFile(expanded)
		if err != nil {
			return nil, false, fmt.Errorf("sftp store: read key %q: %w", expanded, err)
		}
		var signer ssh.Signer
		if cfg.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(keyBytes, []byte(cfg.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey(keyBytes)
		}
		if err != nil {
			return nil, false, fmt.Errorf("sftp store: parse private key %q: %w", expanded, err)
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, false, nil
	}

	if strings.TrimSpace(os.Getenv("SSH_AUTH_SOCK")) == "" {
		return nil, false, fmt.Errorf("sftp store: no authentication method configured (set KeyPath, AuthMethods, or SSH_AUTH_SOCK)")
	}
	return nil, true, nil
}

func expandHome(p string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if p == "~" {
			return home, nil
		}
		return filepath.Join(home, p[2:]), nil
	}
	return p, nil
}

// Name returns the configured store name.
func (s *Store) Name() string {
	return s.name
}

// Type returns "sftp".
func (s *Store) Type() string {
	return "sftp"
}

// Close closes the underlying SFTP and SSH clients if connected.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return s.closeLocked()
}

func (s *Store) closeLocked() error {
	var firstErr error
	if s.sftpClient != nil {
		if err := s.sftpClient.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.sftpClient = nil
	}
	if s.sshClient != nil {
		if err := s.sshClient.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.sshClient = nil
	}
	return firstErr
}

func (s *Store) ensureClient(ctx context.Context) (*sftp.Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return nil, fmt.Errorf("sftp store: client is closed")
	}
	if s.sftpClient != nil {
		return s.sftpClient, nil
	}

	addr := net.JoinHostPort(s.host, strconv.Itoa(s.port))
	dialer := &net.Dialer{Timeout: s.timeout}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("sftp store: dial %s: %w", addr, err)
	}

	authMethods := s.authMethods
	var agentConn net.Conn
	if s.useAgent {
		sock := strings.TrimSpace(os.Getenv("SSH_AUTH_SOCK"))
		if sock == "" {
			_ = rawConn.Close()
			return nil, fmt.Errorf("sftp store: SSH_AUTH_SOCK is empty")
		}
		agentConn, err = dialer.DialContext(ctx, "unix", sock)
		if err != nil {
			_ = rawConn.Close()
			return nil, fmt.Errorf("sftp store: dial SSH agent: %w", err)
		}
		defer func() { _ = agentConn.Close() }()
		ag := agent.NewClient(agentConn)
		authMethods = []ssh.AuthMethod{ssh.PublicKeysCallback(ag.Signers)}
	}

	sshCfg := &ssh.ClientConfig{
		User:            s.user,
		Auth:            authMethods,
		HostKeyCallback: s.hostKeyCB,
		Timeout:         s.timeout,
	}

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = rawConn.Close()
		case <-done:
		}
	}()

	sshConn, chans, reqs, err := ssh.NewClientConn(rawConn, addr, sshCfg)
	close(done)
	if err != nil {
		_ = rawConn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("sftp store: ssh handshake %s: %w", addr, err)
	}

	sshClient := ssh.NewClient(sshConn, chans, reqs)
	sftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		_ = sshClient.Close()
		return nil, fmt.Errorf("sftp store: start sftp session: %w", err)
	}

	s.sshClient = sshClient
	s.sftpClient = sftpClient
	return sftpClient, nil
}

func (s *Store) resetClientIf(bad *sftp.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sftpClient == bad {
		_ = s.closeLocked()
	}
}

func (s *Store) remotePath(key string) string {
	if s.rootPath == "" || s.rootPath == "." {
		return key
	}
	return path.Join(s.rootPath, key)
}

func (s *Store) rootDir() string {
	if s.rootPath == "" {
		return "."
	}
	return s.rootPath
}

// Put writes r atomically to key via a temporary file in the target directory
// followed by PosixRename (with Rename fallback).
func (s *Store) Put(ctx context.Context, key string, r io.Reader, _ int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("sftp store: nil reader for key %q", key)
	}
	if err := store.ValidateKey(key); err != nil {
		return err
	}

	client, err := s.ensureClient(ctx)
	if err != nil {
		return err
	}

	remote := s.remotePath(key)
	dir := path.Dir(remote)
	if dir != "." && dir != "/" {
		if err := client.MkdirAll(dir); err != nil {
			s.maybeReset(client, err)
			return fmt.Errorf("sftp store: mkdir %q: %w", dir, err)
		}
	}

	tmpPath := path.Join(dir, tempFilePrefix+randomSuffix())
	f, err := client.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		s.maybeReset(client, err)
		return fmt.Errorf("sftp store: create temp %q: %w", key, err)
	}

	cleanup := true
	defer func() {
		if cleanup {
			_ = client.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(f, r); err != nil {
		_ = f.Close()
		s.maybeReset(client, err)
		return fmt.Errorf("sftp store: write %q: %w", key, err)
	}
	if err := f.Chmod(0o600); err != nil && !isSFTPUnsupported(err) {
		_ = f.Close()
		return fmt.Errorf("sftp store: chmod %q: %w", key, err)
	}
	if err := f.Close(); err != nil {
		s.maybeReset(client, err)
		return fmt.Errorf("sftp store: close %q: %w", key, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := s.renameOverwrite(client, tmpPath, remote); err != nil {
		s.maybeReset(client, err)
		return fmt.Errorf("sftp store: rename %q: %w", key, err)
	}
	cleanup = false
	return nil
}

func (s *Store) renameOverwrite(client *sftp.Client, src, dst string) error {
	if _, ok := client.HasExtension("posix-rename@openssh.com"); ok {
		err := client.PosixRename(src, dst)
		if err == nil || !isSFTPUnsupported(err) {
			return err
		}
	}
	err := client.Rename(src, dst)
	if err == nil {
		return nil
	}
	// Standard SFTP v3 Rename may fail if destination already exists.
	if _, statErr := client.Stat(dst); statErr == nil {
		if rmErr := client.Remove(dst); rmErr == nil || isSFTPNotFound(rmErr) {
			return client.Rename(src, dst)
		}
	}
	return err
}

// PutIfAbsent atomically creates key using O_WRONLY|O_CREATE|O_EXCL, returning
// store.ErrAlreadyExists if key already exists.
func (s *Store) PutIfAbsent(ctx context.Context, key string, r io.Reader, _ int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("sftp store: nil reader for key %q", key)
	}
	if err := store.ValidateKey(key); err != nil {
		return err
	}

	client, err := s.ensureClient(ctx)
	if err != nil {
		return err
	}

	remote := s.remotePath(key)
	dir := path.Dir(remote)
	if dir != "." && dir != "/" {
		if err := client.MkdirAll(dir); err != nil {
			s.maybeReset(client, err)
			return fmt.Errorf("sftp store: mkdir %q: %w", dir, err)
		}
	}

	f, err := client.OpenFile(remote, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		if isSFTPAlreadyExists(err) {
			return fmt.Errorf("%w: %s", store.ErrAlreadyExists, key)
		}
		if _, statErr := client.Stat(remote); statErr == nil {
			return fmt.Errorf("%w: %s", store.ErrAlreadyExists, key)
		}
		s.maybeReset(client, err)
		return fmt.Errorf("sftp store: exclusive create %q: %w", key, err)
	}

	cleanup := true
	defer func() {
		if cleanup {
			_ = client.Remove(remote)
		}
	}()

	if _, err := io.Copy(f, r); err != nil {
		_ = f.Close()
		s.maybeReset(client, err)
		return fmt.Errorf("sftp store: write %q: %w", key, err)
	}
	if err := f.Chmod(0o600); err != nil && !isSFTPUnsupported(err) {
		_ = f.Close()
		return fmt.Errorf("sftp store: chmod %q: %w", key, err)
	}
	if err := f.Close(); err != nil {
		s.maybeReset(client, err)
		return fmt.Errorf("sftp store: close %q: %w", key, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// Get opens key for reading, returning store.ErrNotFound if it does not exist.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidateKey(key); err != nil {
		return nil, err
	}

	client, err := s.ensureClient(ctx)
	if err != nil {
		return nil, err
	}

	f, err := client.Open(s.remotePath(key))
	if err != nil {
		if isSFTPNotFound(err) {
			return nil, fmt.Errorf("%w: %s", store.ErrNotFound, key)
		}
		s.maybeReset(client, err)
		return nil, fmt.Errorf("sftp store: open %q: %w", key, err)
	}

	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		if isSFTPNotFound(err) {
			return nil, fmt.Errorf("%w: %s", store.ErrNotFound, key)
		}
		return nil, fmt.Errorf("sftp store: stat %q: %w", key, err)
	}
	if info.IsDir() {
		_ = f.Close()
		return nil, fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	return f, nil
}

// Stat returns metadata for key, or store.ErrNotFound if missing.
func (s *Store) Stat(ctx context.Context, key string) (store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return store.ObjectInfo{}, err
	}
	if err := store.ValidateKey(key); err != nil {
		return store.ObjectInfo{}, err
	}

	client, err := s.ensureClient(ctx)
	if err != nil {
		return store.ObjectInfo{}, err
	}

	info, err := client.Stat(s.remotePath(key))
	if err != nil {
		if isSFTPNotFound(err) {
			return store.ObjectInfo{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
		}
		s.maybeReset(client, err)
		return store.ObjectInfo{}, fmt.Errorf("sftp store: stat %q: %w", key, err)
	}
	if info.IsDir() {
		return store.ObjectInfo{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	return store.ObjectInfo{
		Key:     key,
		Size:    info.Size(),
		ModTime: info.ModTime(),
	}, nil
}

// List returns all objects whose keys begin with prefix, sorted by Key.
func (s *Store) List(ctx context.Context, prefix string) ([]store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidatePrefix(prefix); err != nil {
		return nil, err
	}

	client, err := s.ensureClient(ctx)
	if err != nil {
		return nil, err
	}

	type dirItem struct {
		remoteDir string
		relDir    string
	}
	queue := []dirItem{{remoteDir: s.rootDir(), relDir: ""}}
	var out []store.ObjectInfo

	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cur := queue[0]
		queue = queue[1:]

		entries, err := client.ReadDir(cur.remoteDir)
		if err != nil {
			if isSFTPNotFound(err) {
				continue
			}
			s.maybeReset(client, err)
			return nil, fmt.Errorf("sftp store: readdir %q: %w", cur.remoteDir, err)
		}

		for _, entry := range entries {
			name := entry.Name()
			if name == "." || name == ".." {
				continue
			}
			rel := name
			if cur.relDir != "" {
				rel = cur.relDir + "/" + name
			}
			if entry.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if entry.IsDir() {
				if local.DirMayMatchPrefix(rel, prefix) {
					queue = append(queue, dirItem{
						remoteDir: path.Join(cur.remoteDir, name),
						relDir:    rel,
					})
				}
				continue
			}
			if local.IsTempName(name) {
				continue
			}
			if prefix != "" && !strings.HasPrefix(rel, prefix) {
				continue
			}
			out = append(out, store.ObjectInfo{
				Key:     rel,
				Size:    entry.Size(),
				ModTime: entry.ModTime(),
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

	client, err := s.ensureClient(ctx)
	if err != nil {
		return err
	}

	remote := s.remotePath(key)
	info, err := client.Stat(remote)
	if err != nil {
		if isSFTPNotFound(err) {
			return fmt.Errorf("%w: %s", store.ErrNotFound, key)
		}
		s.maybeReset(client, err)
		return fmt.Errorf("sftp store: stat %q: %w", key, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}

	if err := client.Remove(remote); err != nil {
		if isSFTPNotFound(err) {
			return fmt.Errorf("%w: %s", store.ErrNotFound, key)
		}
		s.maybeReset(client, err)
		return fmt.Errorf("sftp store: remove %q: %w", key, err)
	}
	return nil
}

// Ping verifies SSH/SFTP connectivity and that RootPath is a readable directory.
func (s *Store) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	client, err := s.ensureClient(ctx)
	if err != nil {
		return err
	}
	root := s.rootDir()
	info, err := client.Stat(root)
	if err != nil {
		s.maybeReset(client, err)
		return fmt.Errorf("sftp store: ping %q: %w", root, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("sftp store: ping %q: not a directory", root)
	}
	if _, err := client.ReadDir(root); err != nil {
		s.maybeReset(client, err)
		return fmt.Errorf("sftp store: ping readdir %q: %w", root, err)
	}
	return nil
}

func (s *Store) maybeReset(client *sftp.Client, err error) {
	if errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) ||
		errors.Is(err, sftp.ErrSSHFxConnectionLost) ||
		errors.Is(err, sftp.ErrSSHFxNoConnection) {
		s.resetClientIf(client)
		return
	}
	var st *sftp.StatusError
	if errors.As(err, &st) {
		code := st.FxCode()
		if code == sftp.ErrSSHFxConnectionLost || code == sftp.ErrSSHFxNoConnection {
			s.resetClientIf(client)
		}
	}
}

func isSFTPNotFound(err error) bool {
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	var st *sftp.StatusError
	return errors.As(err, &st) && st.FxCode() == sftp.ErrSSHFxNoSuchFile
}

func isSFTPAlreadyExists(err error) bool {
	if errors.Is(err, os.ErrExist) {
		return true
	}
	var st *sftp.StatusError
	return errors.As(err, &st) && st.Code == sshFxAlreadyExists
}

func isSFTPUnsupported(err error) bool {
	var st *sftp.StatusError
	return errors.As(err, &st) && st.FxCode() == sftp.ErrSSHFxOpUnsupported
}

func randomSuffix() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}
