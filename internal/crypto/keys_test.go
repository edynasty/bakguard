package crypto_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/bakguard/internal/crypto"
)

func TestKeyWrapAndKeyFile(t *testing.T) {
	dek, keyID, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK failed: %v", err)
	}
	if len(dek) != 32 {
		t.Fatalf("len(dek) = %d, want 32", len(dek))
	}

	sum := sha256.Sum256(dek)
	wantKeyID := hex.EncodeToString(sum[:])[:16]
	if keyID != wantKeyID {
		t.Fatalf("keyID = %q, want %q", keyID, wantKeyID)
	}
	if got := crypto.KeyID(dek); got != wantKeyID {
		t.Fatalf("crypto.KeyID(dek) = %q, want %q", got, wantKeyID)
	}

	passphrase := "correct-horse-battery-staple"
	params, err := crypto.WrapDEKWithPassphrase(dek, passphrase)
	if err != nil {
		t.Fatalf("WrapDEKWithPassphrase failed: %v", err)
	}
	if params.KeyID != wantKeyID {
		t.Errorf("params.KeyID = %q, want %q", params.KeyID, wantKeyID)
	}
	if params.KDF != "argon2id" {
		t.Errorf("params.KDF = %q, want argon2id", params.KDF)
	}
	if params.Time != 3 || params.MemoryKB != 64*1024 || params.Threads != 4 {
		t.Errorf("unexpected Argon2id params: time=%d memoryKB=%d threads=%d", params.Time, params.MemoryKB, params.Threads)
	}

	salt, err := base64.StdEncoding.DecodeString(params.SaltB64)
	if err != nil || len(salt) != 16 {
		t.Fatalf("SaltB64 invalid: len=%d err=%v", len(salt), err)
	}
	wrapped, err := base64.StdEncoding.DecodeString(params.WrappedDEKB64)
	if err != nil || len(wrapped) != 12+32+16 {
		t.Fatalf("WrappedDEKB64 invalid: len=%d err=%v", len(wrapped), err)
	}

	unwrapped, err := crypto.UnwrapDEKWithPassphrase(params, passphrase)
	if err != nil {
		t.Fatalf("UnwrapDEKWithPassphrase with right passphrase failed: %v", err)
	}
	if !bytes.Equal(unwrapped, dek) {
		t.Fatalf("unwrapped DEK mismatch")
	}

	if _, err := crypto.UnwrapDEKWithPassphrase(params, "wrong-passphrase"); err == nil {
		t.Fatal("UnwrapDEKWithPassphrase succeeded with wrong passphrase, want error")
	}

	tamperedKeyID := *params
	tamperedKeyID.KeyID = "0000000000000000"
	if _, err := crypto.UnwrapDEKWithPassphrase(&tamperedKeyID, passphrase); err == nil {
		t.Fatal("UnwrapDEKWithPassphrase succeeded with tampered KeyID, want error")
	}

	tamperedWrapped := *params
	wrappedCopy := append([]byte(nil), wrapped...)
	wrappedCopy[len(wrappedCopy)-1] ^= 0xff
	tamperedWrapped.WrappedDEKB64 = base64.StdEncoding.EncodeToString(wrappedCopy)
	if _, err := crypto.UnwrapDEKWithPassphrase(&tamperedWrapped, passphrase); err == nil {
		t.Fatal("UnwrapDEKWithPassphrase succeeded with tampered ciphertext, want error")
	}

	tmpDir := t.TempDir()
	keyPath := filepath.Join(tmpDir, "credentials", "vault.key")
	if err := crypto.SaveKeyFile(keyPath, dek); err != nil {
		t.Fatalf("SaveKeyFile failed: %v", err)
	}

	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("Stat keyfile failed: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("keyfile permissions = %o, want 0600", info.Mode().Perm())
	}

	loaded, err := crypto.LoadKeyFile(keyPath)
	if err != nil {
		t.Fatalf("LoadKeyFile failed: %v", err)
	}
	if !bytes.Equal(loaded, dek) {
		t.Fatal("LoadKeyFile returned different bytes than saved DEK")
	}

	// Verify LoadKeyFile also accepts valid 32-byte base64 keyfiles.
	b64Path := filepath.Join(tmpDir, "b64.key")
	if err := os.WriteFile(b64Path, []byte(base64.StdEncoding.EncodeToString(dek)+"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile b64.key failed: %v", err)
	}
	loadedB64, err := crypto.LoadKeyFile(b64Path)
	if err != nil {
		t.Fatalf("LoadKeyFile(b64) failed: %v", err)
	}
	if !bytes.Equal(loadedB64, dek) {
		t.Fatal("LoadKeyFile(b64) returned different bytes than DEK")
	}

	// Verify LoadKeyFile rejects malformed or wrong-length keyfiles.
	badPath := filepath.Join(tmpDir, "bad.key")
	if err := os.WriteFile(badPath, []byte("not-a-valid-key\n"), 0o600); err != nil {
		t.Fatalf("WriteFile bad.key failed: %v", err)
	}
	if _, err := crypto.LoadKeyFile(badPath); err == nil {
		t.Fatal("LoadKeyFile succeeded on invalid keyfile, want error")
	}

	shortPath := filepath.Join(tmpDir, "short.key")
	if err := os.WriteFile(shortPath, []byte(hex.EncodeToString(dek[:16])+"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile short.key failed: %v", err)
	}
	if _, err := crypto.LoadKeyFile(shortPath); err == nil {
		t.Fatal("LoadKeyFile succeeded on 16-byte keyfile, want error")
	}
}
