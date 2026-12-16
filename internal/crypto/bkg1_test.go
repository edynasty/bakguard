package crypto_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"testing"

	"github.com/edynasty/bakguard/internal/crypto"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func deterministicData(size int) []byte {
	out := make([]byte, size)
	for i := range out {
		out[i] = byte((i*31 + i/257) & 0xff)
	}
	return out
}

func TestBKG1UnencryptedCompressedRoundTrip(t *testing.T) {
	plain := bytes.Repeat([]byte("bakguard-zstd-compressible-line-0123456789\n"), 4096)
	wantHash := sha256Hex(plain)

	var encoded bytes.Buffer
	encStats, err := crypto.EncodeStream(&encoded, bytes.NewReader(plain), crypto.EncodeOptions{
		Compress: true,
		Encrypt:  false,
	})
	if err != nil {
		t.Fatalf("EncodeStream failed: %v", err)
	}

	wire := encoded.Bytes()
	if len(wire) < 10 {
		t.Fatalf("encoded length %d < 10", len(wire))
	}
	if string(wire[0:4]) != "BKG1" {
		t.Errorf("magic = %q, want BKG1", string(wire[0:4]))
	}
	if wire[4] != 0x01 {
		t.Errorf("version = %#x, want 0x01", wire[4])
	}
	if wire[5] != crypto.FlagZstd {
		t.Errorf("flags = %#x, want %#x", wire[5], crypto.FlagZstd)
	}
	if gotChunk := binary.BigEndian.Uint32(wire[6:10]); gotChunk != crypto.DefaultChunkSize {
		t.Errorf("chunkSize = %d, want %d", gotChunk, crypto.DefaultChunkSize)
	}
	if encStats.PlainSHA256 != wantHash {
		t.Errorf("encStats.PlainSHA256 = %q, want %q", encStats.PlainSHA256, wantHash)
	}
	if encStats.PlainSize != int64(len(plain)) {
		t.Errorf("encStats.PlainSize = %d, want %d", encStats.PlainSize, len(plain))
	}
	if encStats.EncodedSize != int64(len(wire)) {
		t.Errorf("encStats.EncodedSize = %d, want %d", encStats.EncodedSize, len(wire))
	}
	if encStats.EncodedSize >= encStats.PlainSize {
		t.Errorf("expected zstd compression: encoded=%d plain=%d", encStats.EncodedSize, encStats.PlainSize)
	}

	var decoded bytes.Buffer
	decStats, err := crypto.DecodeStream(&decoded, bytes.NewReader(wire), crypto.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeStream failed: %v", err)
	}
	if decStats != encStats {
		t.Errorf("decStats = %+v, want %+v", decStats, encStats)
	}
	if !bytes.Equal(decoded.Bytes(), plain) {
		t.Fatal("decoded plaintext does not match original")
	}
}

func TestBKG1EncryptedMultiChunkRoundTrip(t *testing.T) {
	dek, _, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK failed: %v", err)
	}

	const chunkSize = 64 * 1024
	const totalSize = 2*1024*1024 + 512*1024 // 2.5 MiB
	plain := deterministicData(totalSize)
	wantHash := sha256Hex(plain)

	for _, compress := range []bool{false, true} {
		name := "raw"
		if compress {
			name = "zstd"
		}
		t.Run(name, func(t *testing.T) {
			var encoded bytes.Buffer
			encStats, err := crypto.EncodeStream(&encoded, bytes.NewReader(plain), crypto.EncodeOptions{
				Compress:  compress,
				Encrypt:   true,
				DEK:       dek,
				ObjectKey: "blobs/sha256/aa/bb/test-multi",
				ChunkSize: chunkSize,
			})
			if err != nil {
				t.Fatalf("EncodeStream failed: %v", err)
			}
			wire := encoded.Bytes()
			if len(wire) < 18 {
				t.Fatalf("encoded length %d < 18", len(wire))
			}
			if string(wire[0:4]) != "BKG1" || wire[4] != 0x01 {
				t.Fatalf("unexpected header: %x", wire[:10])
			}
			wantFlags := byte(crypto.FlagEncrypted)
			if compress {
				wantFlags |= crypto.FlagZstd
			}
			if wire[5] != wantFlags {
				t.Errorf("flags = %#x, want %#x", wire[5], wantFlags)
			}
			if encStats.PlainSHA256 != wantHash || encStats.PlainSize != totalSize {
				t.Fatalf("unexpected encStats: %+v", encStats)
			}

			var decoded bytes.Buffer
			decStats, err := crypto.DecodeStream(&decoded, bytes.NewReader(wire), crypto.DecodeOptions{
				DEK:       dek,
				ObjectKey: "blobs/sha256/aa/bb/test-multi",
			})
			if err != nil {
				t.Fatalf("DecodeStream failed: %v", err)
			}
			if decStats != encStats {
				t.Errorf("decStats = %+v, want %+v", decStats, encStats)
			}
			if !bytes.Equal(decoded.Bytes(), plain) {
				t.Fatal("decoded plaintext mismatch")
			}

			// Wrong DEK must fail.
			otherDEK, _, err := crypto.GenerateDEK()
			if err != nil {
				t.Fatalf("GenerateDEK failed: %v", err)
			}
			if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(wire), crypto.DecodeOptions{
				DEK:       otherDEK,
				ObjectKey: "blobs/sha256/aa/bb/test-multi",
			}); err == nil {
				t.Fatal("DecodeStream succeeded with wrong DEK, want error")
			}
		})
	}
}

func TestBKG1EmptyAndExactBoundary(t *testing.T) {
	dek, _, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK failed: %v", err)
	}

	const chunkSize = 64 * 1024
	cases := []struct {
		name     string
		size     int
		compress bool
	}{
		{name: "empty_raw", size: 0, compress: false},
		{name: "empty_zstd", size: 0, compress: true},
		{name: "exact_1x_chunk_raw", size: chunkSize, compress: false},
		{name: "exact_1x_chunk_zstd", size: chunkSize, compress: true},
		{name: "exact_2x_chunk_raw", size: 2 * chunkSize, compress: false},
		{name: "exact_2x_chunk_zstd", size: 2 * chunkSize, compress: true},
		{name: "exact_1mib_default_raw", size: crypto.DefaultChunkSize, compress: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plain := deterministicData(tc.size)
			useChunk := uint32(chunkSize)
			if tc.size == crypto.DefaultChunkSize {
				useChunk = 0 // verify default chunk size kicks in
			}

			var encoded bytes.Buffer
			encStats, err := crypto.EncodeStream(&encoded, bytes.NewReader(plain), crypto.EncodeOptions{
				Compress:  tc.compress,
				Encrypt:   true,
				DEK:       dek,
				ObjectKey: "blobs/boundary/" + tc.name,
				ChunkSize: useChunk,
			})
			if err != nil {
				t.Fatalf("EncodeStream failed: %v", err)
			}

			wire := encoded.Bytes()
			if len(wire) <= 18 {
				t.Fatalf("expected authenticated :final frame after 18B header, got total %d bytes", len(wire))
			}

			// Walk frames to confirm the stream terminates with an explicit is_final (0x01) frame.
			pos := 18
			seenFinal := false
			for pos < len(wire) {
				if pos+5 > len(wire) {
					t.Fatalf("truncated frame header at offset %d", pos)
				}
				frameLen := int(binary.BigEndian.Uint32(wire[pos : pos+4]))
				frameFlags := wire[pos+4]
				pos += 5
				if pos+frameLen > len(wire) {
					t.Fatalf("truncated frame body at offset %d", pos)
				}
				pos += frameLen
				if frameFlags&0x01 != 0 {
					seenFinal = true
					break
				}
			}
			if !seenFinal || pos != len(wire) {
				t.Fatalf("stream framing invalid: seenFinal=%v pos=%d len=%d", seenFinal, pos, len(wire))
			}

			var decoded bytes.Buffer
			decStats, err := crypto.DecodeStream(&decoded, bytes.NewReader(wire), crypto.DecodeOptions{
				DEK:       dek,
				ObjectKey: "blobs/boundary/" + tc.name,
			})
			if err != nil {
				t.Fatalf("DecodeStream failed: %v", err)
			}
			if decStats != encStats {
				t.Errorf("decStats = %+v, want %+v", decStats, encStats)
			}
			if !bytes.Equal(decoded.Bytes(), plain) {
				t.Fatalf("decoded len=%d != original len=%d", decoded.Len(), len(plain))
			}

			// Truncating 1 byte off the end must always fail (cannot masquerade as valid EOF).
			if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(wire[:len(wire)-1]), crypto.DecodeOptions{
				DEK:       dek,
				ObjectKey: "blobs/boundary/" + tc.name,
			}); err == nil {
				t.Fatal("DecodeStream succeeded on 1-byte truncated stream")
			}
		})
	}
}

func TestBKG1TamperRejection(t *testing.T) {
	dek, _, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK failed: %v", err)
	}

	const chunkSize = 64 * 1024
	plain := deterministicData(2*chunkSize + 777) // 3 frames
	objectKey := "blobs/sha256/ab/cd/tamper-target"

	var encoded bytes.Buffer
	if _, err := crypto.EncodeStream(&encoded, bytes.NewReader(plain), crypto.EncodeOptions{
		Compress:  false,
		Encrypt:   true,
		DEK:       dek,
		ObjectKey: objectKey,
		ChunkSize: chunkSize,
	}); err != nil {
		t.Fatalf("EncodeStream failed: %v", err)
	}
	orig := encoded.Bytes()

	// Locate frame byte offsets [start, end) after 18B header.
	type frameSpan struct {
		start int
		end   int
	}
	var frames []frameSpan
	for pos := 18; pos < len(orig); {
		fLen := int(binary.BigEndian.Uint32(orig[pos : pos+4]))
		end := pos + 5 + fLen
		frames = append(frames, frameSpan{start: pos, end: end})
		pos = end
	}
	if len(frames) != 3 {
		t.Fatalf("expected 3 frames, got %d", len(frames))
	}

	t.Run("flipped_ciphertext_byte", func(t *testing.T) {
		bad := append([]byte(nil), orig...)
		bad[frames[0].start+10] ^= 0x01
		if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(bad), crypto.DecodeOptions{DEK: dek, ObjectKey: objectKey}); err == nil {
			t.Fatal("expected error for flipped ciphertext byte")
		}
	})

	t.Run("flipped_is_final_flag", func(t *testing.T) {
		bad := append([]byte(nil), orig...)
		bad[frames[0].start+4] = 0x01 // lie that frame 0 is final
		if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(bad), crypto.DecodeOptions{DEK: dek, ObjectKey: objectKey}); err == nil {
			t.Fatal("expected error for tampered frame_flags")
		}
	})

	t.Run("truncated_missing_final_frame", func(t *testing.T) {
		truncated := orig[:frames[2].start] // drops final frame cleanly on frame boundary
		if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(truncated), crypto.DecodeOptions{DEK: dek, ObjectKey: objectKey}); err == nil {
			t.Fatal("expected error for truncated stream missing :final frame")
		}
	})

	t.Run("swapped_chunk_order", func(t *testing.T) {
		swapped := make([]byte, 0, len(orig))
		swapped = append(swapped, orig[:18]...)
		swapped = append(swapped, orig[frames[1].start:frames[1].end]...)
		swapped = append(swapped, orig[frames[0].start:frames[0].end]...)
		swapped = append(swapped, orig[frames[2].start:frames[2].end]...)
		if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(swapped), crypto.DecodeOptions{DEK: dek, ObjectKey: objectKey}); err == nil {
			t.Fatal("expected error for swapped chunk order")
		}
	})

	t.Run("trailing_garbage_after_final", func(t *testing.T) {
		trailing := append(append([]byte(nil), orig...), 0x00, 0x01, 0x02)
		if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(trailing), crypto.DecodeOptions{DEK: dek, ObjectKey: objectKey}); err == nil {
			t.Fatal("expected error for trailing bytes after :final frame")
		}
	})

	t.Run("wrong_object_key_aad", func(t *testing.T) {
		if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(orig), crypto.DecodeOptions{DEK: dek, ObjectKey: "blobs/sha256/other/key"}); err == nil {
			t.Fatal("expected error for wrong ObjectKey AAD")
		}
	})

	t.Run("wrong_dek", func(t *testing.T) {
		wrongDEK, _, _ := crypto.GenerateDEK()
		if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(orig), crypto.DecodeOptions{DEK: wrongDEK, ObjectKey: objectKey}); err == nil {
			t.Fatal("expected error for wrong DEK")
		}
	})

	t.Run("downgrade_unencrypted_header_with_dek", func(t *testing.T) {
		var plainEnc bytes.Buffer
		if _, err := crypto.EncodeStream(&plainEnc, bytes.NewReader([]byte("secret")), crypto.EncodeOptions{
			Compress: true,
			Encrypt:  false,
		}); err != nil {
			t.Fatalf("EncodeStream failed: %v", err)
		}
		if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(plainEnc.Bytes()), crypto.DecodeOptions{
			DEK:       dek,
			ObjectKey: objectKey,
		}); err == nil {
			t.Fatal("expected error when DEK is provided for unencrypted stream")
		}
	})

	t.Run("invalid_header_bounds", func(t *testing.T) {
		// Bad magic
		badMagic := append([]byte(nil), orig...)
		badMagic[0] = 'X'
		if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(badMagic), crypto.DecodeOptions{DEK: dek, ObjectKey: objectKey}); err == nil {
			t.Fatal("expected error for invalid magic")
		}

		// Bad version
		badVer := append([]byte(nil), orig...)
		badVer[4] = 0x02
		if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(badVer), crypto.DecodeOptions{DEK: dek, ObjectKey: objectKey}); err == nil {
			t.Fatal("expected error for invalid version")
		}

		// Zero chunk size
		zeroChunk := append([]byte(nil), orig...)
		binary.BigEndian.PutUint32(zeroChunk[6:10], 0)
		if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(zeroChunk), crypto.DecodeOptions{DEK: dek, ObjectKey: objectKey}); err == nil {
			t.Fatal("expected error for zero chunk size")
		}

		// > 16 MiB chunk size
		hugeChunk := append([]byte(nil), orig...)
		binary.BigEndian.PutUint32(hugeChunk[6:10], (16<<20)+1)
		if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(hugeChunk), crypto.DecodeOptions{DEK: dek, ObjectKey: objectKey}); err == nil {
			t.Fatal("expected error for > 16 MiB chunk size")
		}

		// Oversized frame_len (> chunkSize + 16)
		hugeFrame := append([]byte(nil), orig...)
		binary.BigEndian.PutUint32(hugeFrame[frames[0].start:frames[0].start+4], 0x7fffffff)
		if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(hugeFrame), crypto.DecodeOptions{DEK: dek, ObjectKey: objectKey}); err == nil {
			t.Fatal("expected error for oversized frame_len")
		}
	})

	t.Run("unencrypted_zstd_truncated_and_trailing", func(t *testing.T) {
		var zstdWire bytes.Buffer
		if _, err := crypto.EncodeStream(&zstdWire, bytes.NewReader([]byte("hello bakguard")), crypto.EncodeOptions{
			Compress: true,
			Encrypt:  false,
		}); err != nil {
			t.Fatalf("EncodeStream failed: %v", err)
		}
		// Header-only (truncated compressed body) must fail.
		if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(zstdWire.Bytes()[:10]), crypto.DecodeOptions{}); err == nil {
			t.Fatal("expected error for truncated header-only zstd stream")
		}
		// Trailing garbage after zstd stream must fail.
		withGarbage := append(append([]byte(nil), zstdWire.Bytes()...), 0xde, 0xad, 0xbe, 0xef)
		if _, err := crypto.DecodeStream(&bytes.Buffer{}, bytes.NewReader(withGarbage), crypto.DecodeOptions{}); err == nil {
			t.Fatal("expected error for trailing bytes after unencrypted zstd stream")
		}
	})
}

func TestBKG1StreamingIncrementalProgress(t *testing.T) {
	dek, _, err := crypto.GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK failed: %v", err)
	}

	const chunkSize = 32 * 1024
	plainPR, plainPW := io.Pipe()
	wirePR, wirePW := io.Pipe()
	outPR, outPW := io.Pipe()

	encErrCh := make(chan error, 1)
	decErrCh := make(chan error, 1)

	go func() {
		_, err := crypto.EncodeStream(wirePW, plainPR, crypto.EncodeOptions{
			Compress:  false,
			Encrypt:   true,
			DEK:       dek,
			ObjectKey: "stream-progress",
			ChunkSize: chunkSize,
		})
		_ = wirePW.CloseWithError(err)
		encErrCh <- err
	}()

	go func() {
		_, err := crypto.DecodeStream(outPW, wirePR, crypto.DecodeOptions{
			DEK:       dek,
			ObjectKey: "stream-progress",
		})
		_ = outPW.CloseWithError(err)
		decErrCh <- err
	}()

	// Write chunkSize + 1 bytes without closing plainPW; chunk 0 must stream all the way to outPR.
	firstWrite := deterministicData(chunkSize + 1)
	writeDone := make(chan error, 1)
	go func() {
		_, err := plainPW.Write(firstWrite)
		writeDone <- err
	}()

	gotFirstChunk := make([]byte, chunkSize)
	if _, err := io.ReadFull(outPR, gotFirstChunk); err != nil {
		t.Fatalf("failed reading first streamed chunk before input EOF: %v", err)
	}
	if !bytes.Equal(gotFirstChunk, firstWrite[:chunkSize]) {
		t.Fatal("first streamed chunk mismatch")
	}
	if err := <-writeDone; err != nil {
		t.Fatalf("plainPW.Write failed: %v", err)
	}

	// Write remaining tail and close plainPW.
	tail := deterministicData(500)
	if _, err := plainPW.Write(tail); err != nil {
		t.Fatalf("plainPW.Write tail failed: %v", err)
	}
	if err := plainPW.Close(); err != nil {
		t.Fatalf("plainPW.Close failed: %v", err)
	}

	rest, err := io.ReadAll(outPR)
	if err != nil {
		t.Fatalf("ReadAll(outPR) failed: %v", err)
	}
	wantRest := append(append([]byte(nil), firstWrite[chunkSize:]...), tail...)
	if !bytes.Equal(rest, wantRest) {
		t.Fatalf("remaining streamed bytes mismatch: got %d want %d", len(rest), len(wantRest))
	}
	if err := <-encErrCh; err != nil {
		t.Fatalf("EncodeStream error: %v", err)
	}
	if err := <-decErrCh; err != nil {
		t.Fatalf("DecodeStream error: %v", err)
	}
}
