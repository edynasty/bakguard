package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	// DEKSize is the byte length of an AES-256 data encryption key.
	DEKSize = 32

	// Argon2Time is the Argon2id time cost (iterations) used to wrap DEKs.
	Argon2Time uint32 = 3
	// Argon2MemoryKB is the Argon2id memory cost in KiB (64 MiB).
	Argon2MemoryKB uint32 = 64 * 1024
	// Argon2Threads is the Argon2id parallelism degree.
	Argon2Threads uint8 = 4

	dekWrapAAD        = "bakguard:dek:v1"
	keyWrapSaltSize   = 16
	maxArgon2Time     = 64
	maxArgon2MemoryKB = 1024 * 1024
	maxArgon2Threads  = 64
)

// KeyWrapParams describes how a repository's 32-byte DEK is stored or wrapped
// with a passphrase using Argon2id and AES-256-GCM.
type KeyWrapParams struct {
	Mode          string `json:"mode"`
	KeyID         string `json:"key_id,omitempty"`
	KDF           string `json:"kdf,omitempty"`
	SaltB64       string `json:"salt,omitempty"`
	WrappedDEKB64 string `json:"wrapped_dek,omitempty"`
	Time          uint32 `json:"time,omitempty"`
	MemoryKB      uint32 `json:"memory_kb,omitempty"`
	Threads       uint8  `json:"threads,omitempty"`
}

// GenerateDEK generates a random 32-byte AES-256 DEK and returns it along with
// its 16-character KeyID.
func GenerateDEK() (dek []byte, keyID string, err error) {
	dek = make([]byte, DEKSize)
	if _, err := io.ReadFull(rand.Reader, dek); err != nil {
		return nil, "", fmt.Errorf("generate DEK: %w", err)
	}
	return dek, KeyID(dek), nil
}

// KeyID returns the first 16 lowercase hex characters of SHA-256(dek), or "" if
// dek is empty.
func KeyID(dek []byte) string {
	if len(dek) == 0 {
		return ""
	}
	sum := sha256.Sum256(dek)
	return hex.EncodeToString(sum[:])[:16]
}

// WrapDEKWithPassphrase derives a 32-byte KEK from passphrase using Argon2id
// (time=3, memory=64 MiB, threads=4) and wraps dek with AES-256-GCM.
func WrapDEKWithPassphrase(dek []byte, passphrase string) (*KeyWrapParams, error) {
	if len(dek) != DEKSize {
		return nil, fmt.Errorf("wrap DEK: invalid key length %d (want %d)", len(dek), DEKSize)
	}
	if passphrase == "" {
		return nil, errors.New("wrap DEK: passphrase must not be empty")
	}

	salt := make([]byte, keyWrapSaltSize)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("wrap DEK: generate salt: %w", err)
	}

	kek := argon2.IDKey([]byte(passphrase), salt, Argon2Time, Argon2MemoryKB, Argon2Threads, DEKSize)
	defer clear(kek)

	gcm, err := newAES256GCM(kek)
	if err != nil {
		return nil, fmt.Errorf("wrap DEK: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("wrap DEK: generate nonce: %w", err)
	}

	wrapped := make([]byte, len(nonce), len(nonce)+len(dek)+gcm.Overhead())
	copy(wrapped, nonce)
	wrapped = gcm.Seal(wrapped, nonce, dek, []byte(dekWrapAAD))

	return &KeyWrapParams{
		Mode:          "passphrase",
		KeyID:         KeyID(dek),
		KDF:           "argon2id",
		SaltB64:       base64.StdEncoding.EncodeToString(salt),
		WrappedDEKB64: base64.StdEncoding.EncodeToString(wrapped),
		Time:          Argon2Time,
		MemoryKB:      Argon2MemoryKB,
		Threads:       Argon2Threads,
	}, nil
}

// UnwrapDEKWithPassphrase derives the KEK using params and passphrase and
// decrypts the wrapped 32-byte DEK.
func UnwrapDEKWithPassphrase(params *KeyWrapParams, passphrase string) ([]byte, error) {
	if params == nil {
		return nil, errors.New("unwrap DEK: nil params")
	}
	if passphrase == "" {
		return nil, errors.New("unwrap DEK: passphrase must not be empty")
	}
	if params.Mode != "" && params.Mode != "passphrase" && params.Mode != "aes-256-gcm" {
		return nil, fmt.Errorf("unwrap DEK: unsupported mode %q", params.Mode)
	}
	if params.KDF != "argon2id" {
		return nil, fmt.Errorf("unwrap DEK: unsupported KDF %q", params.KDF)
	}
	if params.Time == 0 || params.Time > maxArgon2Time {
		return nil, fmt.Errorf("unwrap DEK: invalid argon2 time cost %d", params.Time)
	}
	if params.MemoryKB < 8 || params.MemoryKB > maxArgon2MemoryKB {
		return nil, fmt.Errorf("unwrap DEK: invalid argon2 memory cost %d KiB", params.MemoryKB)
	}
	if params.Threads == 0 || params.Threads > maxArgon2Threads {
		return nil, fmt.Errorf("unwrap DEK: invalid argon2 threads %d", params.Threads)
	}

	salt, err := base64.StdEncoding.DecodeString(params.SaltB64)
	if err != nil || len(salt) < 8 {
		return nil, errors.New("unwrap DEK: invalid salt encoding")
	}
	wrapped, err := base64.StdEncoding.DecodeString(params.WrappedDEKB64)
	if err != nil {
		return nil, errors.New("unwrap DEK: invalid wrapped DEK encoding")
	}

	kek := argon2.IDKey([]byte(passphrase), salt, params.Time, params.MemoryKB, params.Threads, DEKSize)
	defer clear(kek)

	gcm, err := newAES256GCM(kek)
	if err != nil {
		return nil, fmt.Errorf("unwrap DEK: %w", err)
	}
	minWrappedLen := gcm.NonceSize() + DEKSize + gcm.Overhead()
	if len(wrapped) < minWrappedLen {
		return nil, errors.New("unwrap DEK: wrapped DEK payload too short")
	}

	nonce := wrapped[:gcm.NonceSize()]
	ct := wrapped[gcm.NonceSize():]
	dek, err := gcm.Open(nil, nonce, ct, []byte(dekWrapAAD))
	if err != nil {
		return nil, errors.New("unwrap DEK: authentication failed (wrong passphrase or corrupted wrap)")
	}
	if len(dek) != DEKSize {
		clear(dek)
		return nil, fmt.Errorf("unwrap DEK: unexpected DEK length %d", len(dek))
	}
	if params.KeyID != "" && KeyID(dek) != params.KeyID {
		clear(dek)
		return nil, errors.New("unwrap DEK: key_id mismatch")
	}
	return dek, nil
}

// SaveKeyFile atomically writes a 32-byte DEK to path with 0600 permissions.
// The keyfile stores the DEK as 64 lowercase hexadecimal characters followed by
// a newline, creating parent directories with 0700 permissions if needed.
func SaveKeyFile(path string, dek []byte) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("save keyfile: empty path")
	}
	if len(dek) != DEKSize {
		return fmt.Errorf("save keyfile: invalid DEK length %d (want %d)", len(dek), DEKSize)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("save keyfile: create dir: %w", err)
	}

	encoded := make([]byte, hex.EncodedLen(DEKSize)+1)
	hex.Encode(encoded[:hex.EncodedLen(DEKSize)], dek)
	encoded[len(encoded)-1] = '\n'
	defer clear(encoded)

	tmp, err := os.CreateTemp(dir, ".tmp-key-*")
	if err != nil {
		return fmt.Errorf("save keyfile: create temp: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("save keyfile: chmod temp: %w", err)
	}
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("save keyfile: write temp: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("save keyfile: sync temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("save keyfile: close temp: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("save keyfile: rename: %w", err)
	}
	cleanup = false
	return nil
}

// LoadKeyFile reads and validates a 32-byte DEK from path. It accepts either
// 64 hexadecimal characters (the format written by SaveKeyFile) or base64
// (standard or unpadded) encoding of exactly 32 bytes, ignoring surrounding
// whitespace.
func LoadKeyFile(path string) ([]byte, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("load keyfile: empty path")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("load keyfile %q: %w", path, err)
	}
	defer clear(data)

	trimmed := strings.TrimSpace(string(data))
	if len(trimmed) == hex.EncodedLen(DEKSize) {
		if dek, err := hex.DecodeString(trimmed); err == nil && len(dek) == DEKSize {
			return dek, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		if dek, err := enc.DecodeString(trimmed); err == nil && len(dek) == DEKSize {
			return dek, nil
		}
	}
	return nil, fmt.Errorf("load keyfile %q: invalid format (expected 32-byte hex or base64 DEK)", path)
}

func newAES256GCM(dek []byte) (cipher.AEAD, error) {
	if len(dek) != DEKSize {
		return nil, fmt.Errorf("invalid DEK length %d (want %d)", len(dek), DEKSize)
	}
	block, err := aes.NewCipher(dek)
	if err != nil {
		return nil, fmt.Errorf("init AES cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init AES-GCM: %w", err)
	}
	return gcm, nil
}
