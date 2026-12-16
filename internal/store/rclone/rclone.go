package rclonestore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/edynasty/bakguard/internal/store"
)

const (
	defaultBinary  = "rclone"
	maxStderrBytes = 64 << 10
)

// CommandRunner abstracts command execution for hermetic testing of rclone calls.
type CommandRunner interface {
	Run(ctx context.Context, name string, args []string, stdin io.Reader) (stdout, stderr []byte, err error)
	OpenStdout(ctx context.Context, name string, args []string) (io.ReadCloser, error)
}

// Config configures an rclone CLI-backed store.Store.
type Config struct {
	Name   string
	Remote string
	Prefix string
	Binary string
	Runner CommandRunner
}

// Store implements store.Store via the rclone CLI. It deliberately does NOT
// implement store.AtomicLocker.
type Store struct {
	name   string
	remote string
	prefix string
	binary string
	runner CommandRunner
}

// New validates cfg and constructs an rclone Store.
func New(cfg Config) (*Store, error) {
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		return nil, fmt.Errorf("rclone store: name is required")
	}

	remote, err := validateRemote(cfg.Remote)
	if err != nil {
		return nil, err
	}

	prefix := strings.Trim(strings.TrimSpace(cfg.Prefix), "/")
	if prefix != "" {
		if err := store.ValidatePrefix(prefix); err != nil {
			return nil, fmt.Errorf("rclone store: invalid prefix: %w", err)
		}
	}

	binary := strings.TrimSpace(cfg.Binary)
	if binary == "" {
		binary = defaultBinary
	}

	runner := cfg.Runner
	if runner == nil {
		runner = osExecRunner{}
	}

	return &Store{
		name:   name,
		remote: remote,
		prefix: prefix,
		binary: binary,
		runner: runner,
	}, nil
}

// Name returns the configured store name.
func (s *Store) Name() string {
	return s.name
}

// Type returns "rclone".
func (s *Store) Type() string {
	return "rclone"
}

// Put writes r to key using `rclone rcat`.
func (s *Store) Put(ctx context.Context, key string, r io.Reader, _ int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("rclone store: nil reader for key %q", key)
	}
	if err := store.ValidateKey(key); err != nil {
		return err
	}

	_, stderr, err := s.runner.Run(ctx, s.binary, []string{"rcat", "--", s.target(key)}, r)
	if err != nil {
		return fmt.Errorf("rclone store: put %q: %w (%s)", key, err, strings.TrimSpace(string(stderr)))
	}
	return nil
}

// Get opens key for streaming reads via `rclone cat`, returning store.ErrNotFound
// if the object does not exist.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidateKey(key); err != nil {
		return nil, err
	}

	if _, err := s.Stat(ctx, key); err != nil {
		return nil, err
	}
	rc, err := s.runner.OpenStdout(ctx, s.binary, []string{"cat", "--", s.target(key)})
	if err != nil {
		if isRcloneNotFound(err, nil) {
			return nil, fmt.Errorf("%w: %s", store.ErrNotFound, key)
		}
		return nil, fmt.Errorf("rclone store: get %q: %w", key, err)
	}
	return rc, nil
}

type rcloneJSONItem struct {
	Path    string `json:"Path"`
	Name    string `json:"Name"`
	Size    int64  `json:"Size"`
	ModTime string `json:"ModTime"`
	IsDir   bool   `json:"IsDir"`
}

// Stat returns metadata for key via `rclone lsjson --stat`.
func (s *Store) Stat(ctx context.Context, key string) (store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return store.ObjectInfo{}, err
	}
	if err := store.ValidateKey(key); err != nil {
		return store.ObjectInfo{}, err
	}

	stdout, stderr, err := s.runner.Run(ctx, s.binary, []string{"lsjson", "--stat", "--", s.target(key)}, nil)
	if err != nil {
		if isRcloneNotFound(err, stderr) {
			return store.ObjectInfo{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
		}
		return store.ObjectInfo{}, fmt.Errorf("rclone store: stat %q: %w (%s)", key, err, strings.TrimSpace(string(stderr)))
	}

	var item rcloneJSONItem
	if err := json.Unmarshal(bytes.TrimSpace(stdout), &item); err != nil {
		return store.ObjectInfo{}, fmt.Errorf("rclone store: parse stat %q: %w", key, err)
	}
	if item.IsDir {
		return store.ObjectInfo{}, fmt.Errorf("%w: %s", store.ErrNotFound, key)
	}
	modTime, err := parseRcloneTime(item.ModTime)
	if err != nil {
		modTime = time.Now().UTC()
	}
	return store.ObjectInfo{
		Key:     key,
		Size:    max(0, item.Size),
		ModTime: modTime,
	}, nil
}

// List enumerates objects matching prefix via `rclone lsjson -R --files-only`.
func (s *Store) List(ctx context.Context, prefix string) ([]store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidatePrefix(prefix); err != nil {
		return nil, err
	}

	listRelDir := dirPrefixForList(prefix)
	target := s.dirTarget(listRelDir)
	stdout, stderr, err := s.runner.Run(ctx, s.binary, []string{"lsjson", "-R", "--files-only", "--", target}, nil)
	if err != nil {
		if isRcloneNotFound(err, stderr) {
			return nil, nil
		}
		return nil, fmt.Errorf("rclone store: list %q: %w (%s)", prefix, err, strings.TrimSpace(string(stderr)))
	}

	trimmed := bytes.TrimSpace(stdout)
	if len(trimmed) == 0 {
		return nil, nil
	}
	var items []rcloneJSONItem
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, fmt.Errorf("rclone store: parse list %q: %w", prefix, err)
	}

	out := make([]store.ObjectInfo, 0, len(items))
	for _, it := range items {
		if it.IsDir {
			continue
		}
		rel := strings.TrimPrefix(it.Path, "/")
		if listRelDir != "" {
			rel = listRelDir + "/" + rel
		}
		if prefix != "" && !strings.HasPrefix(rel, prefix) {
			continue
		}
		modTime, _ := parseRcloneTime(it.ModTime)
		out = append(out, store.ObjectInfo{
			Key:     rel,
			Size:    max(0, it.Size),
			ModTime: modTime,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].Key < out[j].Key
	})
	return out, nil
}

// Delete removes key via `rclone deletefile`, returning store.ErrNotFound if missing.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := store.ValidateKey(key); err != nil {
		return err
	}

	_, stderr, err := s.runner.Run(ctx, s.binary, []string{"deletefile", "--", s.target(key)}, nil)
	if err != nil {
		if isRcloneNotFound(err, stderr) {
			return fmt.Errorf("%w: %s", store.ErrNotFound, key)
		}
		return fmt.Errorf("rclone store: delete %q: %w (%s)", key, err, strings.TrimSpace(string(stderr)))
	}
	return nil
}

// Ping verifies remote reachability via `rclone lsf --max-depth 1`.
func (s *Store) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	_, stderr, err := s.runner.Run(ctx, s.binary, []string{"lsf", "--max-depth", "1", "--", s.dirTarget("")}, nil)
	if err == nil {
		return nil
	}
	if s.prefix != "" && isRcloneNotFound(err, stderr) {
		_, rootStderr, rootErr := s.runner.Run(ctx, s.binary, []string{"lsf", "--max-depth", "1", "--", s.remote + ":"}, nil)
		if rootErr == nil {
			return nil
		}
		return fmt.Errorf("rclone store: ping %q: %w (%s)", s.remote, rootErr, strings.TrimSpace(string(rootStderr)))
	}
	return fmt.Errorf("rclone store: ping %q: %w (%s)", s.remote, err, strings.TrimSpace(string(stderr)))
}

func validateRemote(raw string) (string, error) {
	remote := strings.TrimSpace(raw)
	remote = strings.TrimSuffix(remote, ":")
	if remote == "" {
		return "", fmt.Errorf("rclone store: remote is required")
	}
	if strings.HasPrefix(remote, "-") {
		return "", fmt.Errorf("rclone store: invalid remote %q: must not start with '-'", raw)
	}
	for _, r := range remote {
		if r == ':' || r == '/' || r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", fmt.Errorf("rclone store: invalid remote %q: contains forbidden character", raw)
		}
	}
	return remote, nil
}

func (s *Store) target(key string) string {
	if s.prefix == "" {
		return s.remote + ":" + key
	}
	return s.remote + ":" + s.prefix + "/" + key
}

func (s *Store) dirTarget(relDir string) string {
	joined := s.prefix
	if relDir != "" {
		if joined == "" {
			joined = relDir
		} else {
			joined = joined + "/" + relDir
		}
	}
	if joined == "" {
		return s.remote + ":"
	}
	return s.remote + ":" + joined
}

func dirPrefixForList(prefix string) string {
	if prefix == "" {
		return ""
	}
	if strings.HasSuffix(prefix, "/") {
		return strings.TrimSuffix(prefix, "/")
	}
	dir := path.Dir(prefix)
	if dir == "." {
		return ""
	}
	return dir
}

func isRcloneNotFound(err error, stderr []byte) bool {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code := exitErr.ExitCode()
		if code == 3 || code == 4 {
			return true
		}
	}
	msg := strings.ToLower(string(stderr) + " " + err.Error())
	return strings.Contains(msg, "not found") ||
		strings.Contains(msg, "no such file") ||
		strings.Contains(msg, "doesn't exist") ||
		strings.Contains(msg, "does not exist") ||
		strings.Contains(msg, "exit status 3") ||
		strings.Contains(msg, "exit status 4")
}

func parseRcloneTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, fmt.Errorf("empty timestamp")
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp %q", raw)
}

type osExecRunner struct{}

func (osExecRunner) Run(ctx context.Context, name string, args []string, stdin io.Reader) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = stdin
	var stdout bytes.Buffer
	stderr := &limitedBuffer{limit: maxStderrBytes}
	cmd.Stdout = &stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

func (osExecRunner) OpenStdout(ctx context.Context, name string, args []string) (io.ReadCloser, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr := &limitedBuffer{limit: maxStderrBytes}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &cmdReadCloser{
		rc:     stdout,
		cmd:    cmd,
		stderr: stderr,
	}, nil
}

type limitedBuffer struct {
	limit int
	buf   bytes.Buffer
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit > 0 && b.buf.Len() < b.limit {
		remain := b.limit - b.buf.Len()
		if len(p) > remain {
			_, _ = b.buf.Write(p[:remain])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) Bytes() []byte {
	return b.buf.Bytes()
}

func (b *limitedBuffer) String() string {
	return b.buf.String()
}

type cmdReadCloser struct {
	rc     io.ReadCloser
	cmd    *exec.Cmd
	stderr *limitedBuffer

	once     sync.Once
	closeErr error
}

func (c *cmdReadCloser) Read(p []byte) (int, error) {
	n, err := c.rc.Read(p)
	if errors.Is(err, io.EOF) {
		if waitErr := c.wait(); waitErr != nil {
			return n, waitErr
		}
	}
	return n, err
}

func (c *cmdReadCloser) Close() error {
	return c.wait()
}

func (c *cmdReadCloser) wait() error {
	c.once.Do(func() {
		rcErr := c.rc.Close()
		waitErr := c.cmd.Wait()
		if waitErr != nil {
			msg := strings.TrimSpace(c.stderr.String())
			if msg != "" {
				c.closeErr = fmt.Errorf("%w (%s)", waitErr, msg)
			} else {
				c.closeErr = waitErr
			}
			return
		}
		c.closeErr = rcErr
	})
	return c.closeErr
}
