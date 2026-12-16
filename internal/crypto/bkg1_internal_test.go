package crypto

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

func TestBKG1ChunkIndexOverflowRejected(t *testing.T) {
	dek, _, err := GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK failed: %v", err)
	}
	gcm, err := newAES256GCM(dek)
	if err != nil {
		t.Fatalf("newAES256GCM failed: %v", err)
	}

	var prefix [bkg1NoncePrefixSize]byte
	cw := newChunkEncryptWriter(&bytes.Buffer{}, gcm, prefix, "overflow-test", 64)
	cw.chunkIdx = uint64(math.MaxUint32) + 1
	if err := cw.Close(); err == nil {
		t.Fatal("chunkEncryptWriter.Close succeeded past uint32 max, want error")
	}

	// Build a minimal syntactically valid frame header so frameDecryptReader reaches the chunkIdx check.
	var frame [frameHeaderLen]byte
	binary.BigEndian.PutUint32(frame[0:4], uint32(gcm.Overhead()))
	frame[4] = frameFlagFinal
	fr := newFrameDecryptReader(bytes.NewReader(frame[:]), gcm, prefix, "overflow-test", 64)
	fr.chunkIdx = uint64(math.MaxUint32) + 1
	var out [1]byte
	if _, err := fr.Read(out[:]); err == nil {
		t.Fatal("frameDecryptReader.Read succeeded past uint32 max, want error")
	}
}
