package cas

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/crypto"
	"github.com/edynasty/bakguard/internal/store"
)

var (
	// ErrRepoAlreadyExists indicates repo.json already exists in the store.
	ErrRepoAlreadyExists = errors.New("cas: repository already initialized")
	// ErrRepoNotInitialized indicates repo.json does not exist in the store.
	ErrRepoNotInitialized = errors.New("cas: repository not initialized")
	// ErrKeyRequired indicates an encrypted repository was opened without a DEK.
	ErrKeyRequired = errors.New("cas: encryption key required")
	// ErrKeyMismatch indicates the supplied DEK does not match the repository key_id.
	ErrKeyMismatch = errors.New("cas: encryption key mismatch")
	// ErrBlobChecksumMismatch indicates decoded plaintext bytes did not match the expected SHA-256.
	ErrBlobChecksumMismatch = errors.New("cas: blob sha256 mismatch")
	// ErrIncompatibleEncryption indicates two repositories do not share identical encryption settings.
	ErrIncompatibleEncryption = errors.New("cas: incompatible repository encryption")
)

const ioCopyBufSize = 32 * 1024

// Repo provides content-addressed blob and manifest operations over a store.Store.
type Repo struct {
	store  store.Store
	config RepoConfig
	dek    []byte
}

// InitRepo initializes a new CAS repository in s, writing repo.json.
func InitRepo(ctx context.Context, s store.Store, opts InitOptions) (*Repo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errors.New("init repo: nil store")
	}

	if _, err := s.Stat(ctx, RepoConfigKey); err == nil {
		return nil, fmt.Errorf("%w: %s", ErrRepoAlreadyExists, RepoConfigKey)
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("init repo: check %s: %w", RepoConfigKey, err)
	}

	repoID := strings.TrimSpace(opts.RepoID)
	if repoID == "" {
		repoID = NewULID()
	}
	createdAt := opts.CreatedAt.UTC()
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}

	cfg := RepoConfig{
		SchemaVersion: SchemaVersion,
		RepoID:        repoID,
		CreatedAt:     createdAt,
		Encryption:    EncryptionMeta{Mode: EncryptionModeNone},
	}

	var dek []byte
	if !opts.Encrypt {
		if len(opts.DEK) > 0 || opts.Passphrase != "" || opts.WrapParams != nil {
			return nil, errors.New("init repo: encryption material provided while Encrypt is false")
		}
	} else {
		var err error
		dek, err = resolveInitDEK(opts)
		if err != nil {
			return nil, err
		}
		keyID := crypto.KeyID(dek)
		if opts.WrapParams != nil {
			if opts.WrapParams.KeyID != "" && opts.WrapParams.KeyID != keyID {
				return nil, fmt.Errorf("%w: wrap params key_id %s != DEK key_id %s", ErrKeyMismatch, opts.WrapParams.KeyID, keyID)
			}
			cfg.Encryption = EncryptionMeta{
				Mode:          EncryptionModeAES256GCM,
				KeyID:         keyID,
				KDF:           opts.WrapParams.KDF,
				SaltB64:       opts.WrapParams.SaltB64,
				WrappedDEKB64: opts.WrapParams.WrappedDEKB64,
				Time:          opts.WrapParams.Time,
				MemoryKB:      opts.WrapParams.MemoryKB,
				Threads:       opts.WrapParams.Threads,
			}
		} else if opts.Passphrase != "" {
			wp, err := crypto.WrapDEKWithPassphrase(dek, opts.Passphrase)
			if err != nil {
				return nil, fmt.Errorf("init repo: wrap DEK: %w", err)
			}
			cfg.Encryption = EncryptionMeta{
				Mode:          EncryptionModeAES256GCM,
				KeyID:         wp.KeyID,
				KDF:           wp.KDF,
				SaltB64:       wp.SaltB64,
				WrappedDEKB64: wp.WrappedDEKB64,
				Time:          wp.Time,
				MemoryKB:      wp.MemoryKB,
				Threads:       wp.Threads,
			}
		} else {
			cfg.Encryption = EncryptionMeta{
				Mode:  EncryptionModeAES256GCM,
				KeyID: keyID,
			}
		}
	}

	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("init repo: marshal config: %w", err)
	}
	raw = append(raw, '\n')
	if err := s.Put(ctx, RepoConfigKey, bytes.NewReader(raw), int64(len(raw))); err != nil {
		return nil, fmt.Errorf("init repo: write %s: %w", RepoConfigKey, err)
	}

	return &Repo{
		store:  s,
		config: cfg,
		dek:    dek,
	}, nil
}

func resolveInitDEK(opts InitOptions) ([]byte, error) {
	if len(opts.DEK) > 0 {
		if len(opts.DEK) != crypto.DEKSize {
			return nil, fmt.Errorf("init repo: invalid DEK length %d (want %d)", len(opts.DEK), crypto.DEKSize)
		}
		dek := make([]byte, crypto.DEKSize)
		copy(dek, opts.DEK)
		return dek, nil
	}
	if opts.WrapParams != nil && opts.Passphrase != "" {
		dek, err := crypto.UnwrapDEKWithPassphrase(opts.WrapParams, opts.Passphrase)
		if err != nil {
			return nil, fmt.Errorf("init repo: unwrap DEK: %w", err)
		}
		return dek, nil
	}
	dek, _, err := crypto.GenerateDEK()
	if err != nil {
		return nil, fmt.Errorf("init repo: %w", err)
	}
	return dek, nil
}

// ReadRepoConfig reads and validates repo.json from s without requiring decryption keys.
func ReadRepoConfig(ctx context.Context, s store.Store) (RepoConfig, error) {
	if err := ctx.Err(); err != nil {
		return RepoConfig{}, err
	}
	if s == nil {
		return RepoConfig{}, errors.New("read repo config: nil store")
	}

	rc, err := s.Get(ctx, RepoConfigKey)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return RepoConfig{}, fmt.Errorf("%w: %w", ErrRepoNotInitialized, err)
		}
		return RepoConfig{}, fmt.Errorf("read %s: %w", RepoConfigKey, err)
	}
	defer func() { _ = rc.Close() }()

	var cfg RepoConfig
	if err := json.NewDecoder(rc).Decode(&cfg); err != nil {
		return RepoConfig{}, fmt.Errorf("parse %s: %w", RepoConfigKey, err)
	}
	if cfg.SchemaVersion != SchemaVersion {
		return RepoConfig{}, fmt.Errorf("unsupported repo schema_version %d (want %d)", cfg.SchemaVersion, SchemaVersion)
	}
	if cfg.Encryption.Mode == "" {
		cfg.Encryption.Mode = EncryptionModeNone
	}
	return cfg, nil
}

// OpenRepo opens an initialized CAS repository in s using the optional 32-byte DEK.
func OpenRepo(ctx context.Context, s store.Store, dek []byte) (*Repo, error) {
	cfg, err := ReadRepoConfig(ctx, s)
	if err != nil {
		return nil, err
	}

	switch cfg.Encryption.Mode {
	case EncryptionModeNone:
		if len(dek) > 0 {
			return nil, fmt.Errorf("%w: repository is unencrypted", ErrKeyMismatch)
		}
		return &Repo{
			store:  s,
			config: cfg,
		}, nil

	case EncryptionModeAES256GCM, "aes-256-gcm", "passphrase":
		if len(dek) == 0 {
			return nil, ErrKeyRequired
		}
		if len(dek) != crypto.DEKSize {
			return nil, fmt.Errorf("%w: invalid DEK length %d (want %d)", ErrKeyMismatch, len(dek), crypto.DEKSize)
		}
		gotKeyID := crypto.KeyID(dek)
		if cfg.Encryption.KeyID != "" && gotKeyID != cfg.Encryption.KeyID {
			return nil, fmt.Errorf("%w: got key_id %s, want %s", ErrKeyMismatch, gotKeyID, cfg.Encryption.KeyID)
		}
		dekCopy := make([]byte, crypto.DEKSize)
		copy(dekCopy, dek)
		return &Repo{
			store:  s,
			config: cfg,
			dek:    dekCopy,
		}, nil

	default:
		return nil, fmt.Errorf("open repo: unsupported encryption mode %q", cfg.Encryption.Mode)
	}
}

// OpenRepoWithPassphrase opens a passphrase-wrapped CAS repository by deriving the KEK
// from repo.json's Argon2id parameters.
func OpenRepoWithPassphrase(ctx context.Context, s store.Store, passphrase string) (*Repo, error) {
	cfg, err := ReadRepoConfig(ctx, s)
	if err != nil {
		return nil, err
	}
	if cfg.Encryption.Mode == EncryptionModeNone {
		if passphrase != "" {
			return nil, fmt.Errorf("%w: repository is unencrypted", ErrKeyMismatch)
		}
		return OpenRepo(ctx, s, nil)
	}
	wp := cfg.Encryption.KeyWrapParams()
	if wp == nil {
		return nil, errors.New("open repo: repository has no passphrase-wrapped DEK")
	}
	dek, err := crypto.UnwrapDEKWithPassphrase(wp, passphrase)
	if err != nil {
		return nil, fmt.Errorf("open repo: %w", err)
	}
	defer clear(dek)
	return OpenRepo(ctx, s, dek)
}

// Config returns a copy of the repository configuration.
func (r *Repo) Config() RepoConfig {
	return r.config
}

// Store returns the underlying object storage backend.
func (r *Repo) Store() store.Store {
	return r.store
}

// Encrypted reports whether blobs and manifests are encrypted with BKG1 AES-256-GCM.
func (r *Repo) Encrypted() bool {
	return r.config.Encryption.Mode != "" && r.config.Encryption.Mode != EncryptionModeNone
}

// KeyID returns the repository's 16-character DEK identifier, or "" when unencrypted.
func (r *Repo) KeyID() string {
	return r.config.Encryption.KeyID
}

// DEK returns a copy of the repository's 32-byte DEK, or nil when unencrypted.
func (r *Repo) DEK() []byte {
	if len(r.dek) == 0 {
		return nil
	}
	out := make([]byte, len(r.dek))
	copy(out, r.dek)
	return out
}

// HasBlob reports whether the blob for sha256Hex exists in the repository.
func (r *Repo) HasBlob(ctx context.Context, sha256Hex string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	key, err := BlobKey(sha256Hex)
	if err != nil {
		return false, err
	}
	_, err = r.store.Stat(ctx, key)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return false, err
}

// PutBlob streams r through zstd compression (and BKG1 AES-256-GCM encryption if
// enabled) to a bounded-memory temporary file and uploads it under its content
// SHA-256 key if not already present.
func (r *Repo) PutBlob(ctx context.Context, src io.Reader, _ int64) (sha256Hex string, deduped bool, err error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if src == nil {
		return "", false, errors.New("put blob: nil reader")
	}

	if rs, ok := src.(io.ReadSeeker); ok {
		if startOff, seekErr := rs.Seek(0, io.SeekCurrent); seekErr == nil {
			return r.putBlobSeeker(ctx, rs, startOff)
		}
	}

	if !r.Encrypted() {
		return r.putBlobPlainReader(ctx, src)
	}
	return r.putBlobEncryptedReader(ctx, src)
}

func (r *Repo) putBlobSeeker(ctx context.Context, rs io.ReadSeeker, startOff int64) (string, bool, error) {
	h := sha256.New()
	buf := make([]byte, ioCopyBufSize)
	if _, err := io.CopyBuffer(h, rs, buf); err != nil {
		return "", false, fmt.Errorf("put blob: hash plaintext: %w", err)
	}
	shaHex := hex.EncodeToString(h.Sum(nil))

	exists, err := r.HasBlob(ctx, shaHex)
	if err != nil {
		return "", false, fmt.Errorf("put blob: check existence: %w", err)
	}
	if exists {
		return shaHex, true, nil
	}

	if _, err := rs.Seek(startOff, io.SeekStart); err != nil {
		return "", false, fmt.Errorf("put blob: rewind reader: %w", err)
	}

	blobKey, err := BlobKey(shaHex)
	if err != nil {
		return "", false, err
	}
	return r.encodeAndUploadBlob(ctx, rs, blobKey, shaHex)
}

func (r *Repo) putBlobPlainReader(ctx context.Context, src io.Reader) (string, bool, error) {
	encTmp, cleanup, err := createTempFile("bakguard-blob-enc-*")
	if err != nil {
		return "", false, fmt.Errorf("put blob: %w", err)
	}
	defer cleanup()

	stats, err := crypto.EncodeStream(encTmp, src, crypto.EncodeOptions{
		Compress: true,
		Encrypt:  false,
	})
	if err != nil {
		return "", false, fmt.Errorf("put blob: %w", err)
	}

	exists, err := r.HasBlob(ctx, stats.PlainSHA256)
	if err != nil {
		return "", false, fmt.Errorf("put blob: check existence: %w", err)
	}
	if exists {
		return stats.PlainSHA256, true, nil
	}

	blobKey, err := BlobKey(stats.PlainSHA256)
	if err != nil {
		return "", false, err
	}
	if _, err := encTmp.Seek(0, io.SeekStart); err != nil {
		return "", false, fmt.Errorf("put blob: rewind encoded temp: %w", err)
	}
	if err := r.store.Put(ctx, blobKey, encTmp, stats.EncodedSize); err != nil {
		return "", false, fmt.Errorf("put blob: upload %s: %w", blobKey, err)
	}
	return stats.PlainSHA256, false, nil
}

func (r *Repo) putBlobEncryptedReader(ctx context.Context, src io.Reader) (string, bool, error) {
	plainTmp, cleanupPlain, err := createTempFile("bakguard-blob-plain-*")
	if err != nil {
		return "", false, fmt.Errorf("put blob: %w", err)
	}
	defer cleanupPlain()

	h := sha256.New()
	buf := make([]byte, ioCopyBufSize)
	if _, err := io.CopyBuffer(plainTmp, io.TeeReader(src, h), buf); err != nil {
		return "", false, fmt.Errorf("put blob: buffer plaintext: %w", err)
	}
	shaHex := hex.EncodeToString(h.Sum(nil))

	exists, err := r.HasBlob(ctx, shaHex)
	if err != nil {
		return "", false, fmt.Errorf("put blob: check existence: %w", err)
	}
	if exists {
		return shaHex, true, nil
	}

	if _, err := plainTmp.Seek(0, io.SeekStart); err != nil {
		return "", false, fmt.Errorf("put blob: rewind plaintext temp: %w", err)
	}

	blobKey, err := BlobKey(shaHex)
	if err != nil {
		return "", false, err
	}
	return r.encodeAndUploadBlob(ctx, plainTmp, blobKey, shaHex)
}

func (r *Repo) encodeAndUploadBlob(ctx context.Context, src io.Reader, blobKey, expectedSHA256 string) (string, bool, error) {
	encTmp, cleanupEnc, err := createTempFile("bakguard-blob-enc-*")
	if err != nil {
		return "", false, fmt.Errorf("put blob: %w", err)
	}
	defer cleanupEnc()

	stats, err := crypto.EncodeStream(encTmp, src, crypto.EncodeOptions{
		Compress:  true,
		Encrypt:   r.Encrypted(),
		DEK:       r.dek,
		ObjectKey: blobKey,
	})
	if err != nil {
		return "", false, fmt.Errorf("put blob: %w", err)
	}
	if stats.PlainSHA256 != expectedSHA256 {
		return "", false, fmt.Errorf("%w: input changed while streaming (%s != %s)", ErrBlobChecksumMismatch, stats.PlainSHA256, expectedSHA256)
	}

	if _, err := encTmp.Seek(0, io.SeekStart); err != nil {
		return "", false, fmt.Errorf("put blob: rewind encoded temp: %w", err)
	}
	if err := r.store.Put(ctx, blobKey, encTmp, stats.EncodedSize); err != nil {
		return "", false, fmt.Errorf("put blob: upload %s: %w", blobKey, err)
	}
	return stats.PlainSHA256, false, nil
}

// PutBlobKnownHash encodes (compresses/encrypts) src and uploads it directly under
// expectedSHA256 without issuing a redundant remote existence check or extra plaintext
// temp-file hash pass. It still verifies the streamed plaintext SHA-256 matches
// expectedSHA256 before uploading.
func (r *Repo) PutBlobKnownHash(ctx context.Context, src io.Reader, expectedSHA256 string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if src == nil {
		return errors.New("put blob: nil reader")
	}
	blobKey, err := BlobKey(expectedSHA256)
	if err != nil {
		return err
	}
	_, _, err = r.encodeAndUploadBlob(ctx, src, blobKey, expectedSHA256)
	return err
}

// GetBlob downloads, decrypts/decompresses, and verifies the plaintext SHA-256
// of the blob identified by sha256Hex while streaming to dst.
func (r *Repo) GetBlob(ctx context.Context, sha256Hex string, dst io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if dst == nil {
		return errors.New("get blob: nil destination writer")
	}

	blobKey, err := BlobKey(sha256Hex)
	if err != nil {
		return err
	}
	rc, err := r.store.Get(ctx, blobKey)
	if err != nil {
		return fmt.Errorf("get blob %s: %w", sha256Hex, err)
	}
	defer func() { _ = rc.Close() }()

	stats, err := crypto.DecodeStream(dst, rc, crypto.DecodeOptions{
		DEK:       r.dek,
		ObjectKey: blobKey,
	})
	if err != nil {
		return fmt.Errorf("get blob %s: %w", sha256Hex, err)
	}
	if stats.PlainSHA256 != sha256Hex {
		return fmt.Errorf("%w: got %s, want %s", ErrBlobChecksumMismatch, stats.PlainSHA256, sha256Hex)
	}
	return nil
}

// CopyRawBlob copies the raw BKG1-encoded blob for sha256Hex directly to dst
// when both repositories share identical encryption state and DEK.
func (r *Repo) CopyRawBlob(ctx context.Context, dst *Repo, sha256Hex string) error {
	return r.CopyRawBlobWithProgress(ctx, dst, sha256Hex, false, nil)
}

// CopyRawBlobWithProgress streams an encrypted or raw blob from r to dst without re-encoding.
// When skipExistsCheck is true, the caller guarantees dst does not already hold sha256Hex.
// onProgress, if non-nil, receives incremental byte counts read while uploading to dst.
func (r *Repo) CopyRawBlobWithProgress(ctx context.Context, dst *Repo, sha256Hex string, skipExistsCheck bool, onProgress func(delta int64)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if dst == nil {
		return errors.New("copy raw blob: nil destination repo")
	}
	if !r.sameEncryption(dst) {
		return ErrIncompatibleEncryption
	}

	blobKey, err := BlobKey(sha256Hex)
	if err != nil {
		return err
	}
	if !skipExistsCheck {
		exists, err := dst.HasBlob(ctx, sha256Hex)
		if err != nil {
			return fmt.Errorf("copy raw blob %s: check destination: %w", sha256Hex, err)
		}
		if exists {
			return nil
		}
	}

	info, err := r.store.Stat(ctx, blobKey)
	if err != nil {
		return fmt.Errorf("copy raw blob %s: stat source: %w", sha256Hex, err)
	}
	rc, err := r.store.Get(ctx, blobKey)
	if err != nil {
		return fmt.Errorf("copy raw blob %s: get source: %w", sha256Hex, err)
	}
	defer func() { _ = rc.Close() }()

	if info.Size >= 0 {
		var reader io.Reader = rc
		if onProgress != nil {
			reader = &countingReader{r: rc, onRead: onProgress}
		}
		if err := dst.store.Put(ctx, blobKey, reader, info.Size); err != nil {
			return fmt.Errorf("copy raw blob %s: put destination: %w", sha256Hex, err)
		}
		return nil
	}

	tmp, cleanup, err := createTempFile("bakguard-raw-copy-*")
	if err != nil {
		return fmt.Errorf("copy raw blob %s: %w", sha256Hex, err)
	}
	defer cleanup()

	n, err := io.CopyBuffer(tmp, rc, make([]byte, ioCopyBufSize))
	if err != nil {
		return fmt.Errorf("copy raw blob %s: spool: %w", sha256Hex, err)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("copy raw blob %s: rewind: %w", sha256Hex, err)
	}
	var reader io.Reader = tmp
	if onProgress != nil {
		reader = &countingReader{r: tmp, onRead: onProgress}
	}
	if err := dst.store.Put(ctx, blobKey, reader, n); err != nil {
		return fmt.Errorf("copy raw blob %s: put destination: %w", sha256Hex, err)
	}
	return nil
}

type countingReader struct {
	r      io.Reader
	onRead func(delta int64)
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 && c.onRead != nil {
		c.onRead(int64(n))
	}
	return n, err
}

func (r *Repo) sameEncryption(other *Repo) bool {
	if r.Encrypted() != other.Encrypted() {
		return false
	}
	if !r.Encrypted() {
		return true
	}
	return r.KeyID() == other.KeyID() && bytes.Equal(r.dek, other.dek)
}

// DeleteBlob removes the blob identified by sha256Hex from the repository.
func (r *Repo) DeleteBlob(ctx context.Context, sha256Hex string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	blobKey, err := BlobKey(sha256Hex)
	if err != nil {
		return err
	}
	return r.store.Delete(ctx, blobKey)
}

// ListBlobKeys lists all stored blob objects under blobs/sha256/.
func (r *Repo) ListBlobKeys(ctx context.Context) ([]store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return r.store.List(ctx, "blobs/sha256/")
}

// PutManifest writes m to manifests/<host_id>/<snapshot_id>.json, wrapping it in
// a BKG1 encrypted envelope when repository encryption is enabled or writing plain
// JSON otherwise.
func (r *Repo) PutManifest(ctx context.Context, m *ManifestV1) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if m == nil {
		return errors.New("put manifest: nil manifest")
	}

	copyM := *m
	if copyM.SchemaVersion == 0 {
		copyM.SchemaVersion = SchemaVersion
	} else if copyM.SchemaVersion != SchemaVersion {
		return fmt.Errorf("put manifest: unsupported schema_version %d (want %d)", copyM.SchemaVersion, SchemaVersion)
	}

	key, err := ManifestKey(copyM.HostID, copyM.SnapshotID)
	if err != nil {
		return err
	}

	plainJSON, err := json.MarshalIndent(copyM, "", "  ")
	if err != nil {
		return fmt.Errorf("put manifest: marshal: %w", err)
	}
	plainJSON = append(plainJSON, '\n')

	if !r.Encrypted() {
		if err := r.store.Put(ctx, key, bytes.NewReader(plainJSON), int64(len(plainJSON))); err != nil {
			return fmt.Errorf("put manifest %s: %w", key, err)
		}
		return nil
	}

	var encBuf bytes.Buffer
	if _, err := crypto.EncodeStream(&encBuf, bytes.NewReader(plainJSON), crypto.EncodeOptions{
		Compress:  true,
		Encrypt:   true,
		DEK:       r.dek,
		ObjectKey: key,
	}); err != nil {
		return fmt.Errorf("put manifest %s: encode: %w", key, err)
	}
	if err := r.store.Put(ctx, key, bytes.NewReader(encBuf.Bytes()), int64(encBuf.Len())); err != nil {
		return fmt.Errorf("put manifest %s: %w", key, err)
	}
	return nil
}

// GetManifest loads and validates a snapshot manifest by hostID and snapshotID.
func (r *Repo) GetManifest(ctx context.Context, hostID, snapshotID string) (*ManifestV1, error) {
	key, err := ManifestKey(hostID, snapshotID)
	if err != nil {
		return nil, err
	}
	return r.GetManifestByKey(ctx, key)
}

// GetManifestByKey loads and validates a snapshot manifest by its full store object key.
func (r *Repo) GetManifestByKey(ctx context.Context, key string) (*ManifestV1, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := store.ValidateKey(key); err != nil {
		return nil, err
	}

	rc, err := r.store.Get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("get manifest %s: %w", key, err)
	}
	defer func() { _ = rc.Close() }()

	var raw []byte
	if r.Encrypted() {
		var plainBuf bytes.Buffer
		if _, err := crypto.DecodeStream(&plainBuf, rc, crypto.DecodeOptions{
			DEK:       r.dek,
			ObjectKey: key,
		}); err != nil {
			return nil, fmt.Errorf("get manifest %s: decrypt: %w", key, err)
		}
		raw = plainBuf.Bytes()
	} else {
		var err error
		raw, err = io.ReadAll(rc)
		if err != nil {
			return nil, fmt.Errorf("get manifest %s: read: %w", key, err)
		}
	}

	var m ManifestV1
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("get manifest %s: parse json: %w", key, err)
	}
	if m.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("get manifest %s: unsupported schema_version %d", key, m.SchemaVersion)
	}
	return &m, nil
}

// ListManifestKeys returns all manifest object metadata entries under manifests/.
func (r *Repo) ListManifestKeys(ctx context.Context) ([]store.ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items, err := r.store.List(ctx, "manifests/")
	if err != nil {
		return nil, err
	}
	out := make([]store.ObjectInfo, 0, len(items))
	for _, item := range items {
		if strings.HasSuffix(item.Key, ".json") {
			out = append(out, item)
		}
	}
	return out, nil
}

// DeleteManifest deletes the manifest object for hostID and snapshotID.
func (r *Repo) DeleteManifest(ctx context.Context, hostID, snapshotID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	key, err := ManifestKey(hostID, snapshotID)
	if err != nil {
		return err
	}
	return r.store.Delete(ctx, key)
}

func createTempFile(pattern string) (*os.File, func(), error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return nil, nil, fmt.Errorf("create temp file: %w", err)
	}
	path := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(path)
	}
	return f, cleanup, nil
}
