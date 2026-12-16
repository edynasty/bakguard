package crypto

import (
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"
	"strconv"

	"github.com/klauspost/compress/zstd"
)

const (
	// DefaultChunkSize is the default BKG1 plaintext chunk size (1 MiB).
	DefaultChunkSize = 1 << 20
	// MaxChunkSize is the maximum allowed BKG1 chunk size (16 MiB).
	MaxChunkSize = 16 << 20

	// FlagZstd indicates the payload is zstd-compressed.
	FlagZstd = 0x01
	// FlagEncrypted indicates the payload is framed and encrypted with AES-256-GCM.
	FlagEncrypted = 0x02

	bkg1Magic           = "BKG1"
	bkg1Version         = 0x01
	bkg1BaseHeaderLen   = 10
	bkg1NoncePrefixSize = 8
	bkg1EncHeaderLen    = bkg1BaseHeaderLen + bkg1NoncePrefixSize
	frameHeaderLen      = 5
	frameFlagFinal      = 0x01
	streamCopyBufSize   = 32 * 1024
)

// EncodeOptions configures streaming BKG1 encoding.
type EncodeOptions struct {
	Compress  bool
	Encrypt   bool
	DEK       []byte
	ObjectKey string
	ChunkSize uint32
}

// DecodeOptions configures streaming BKG1 decoding.
type DecodeOptions struct {
	DEK       []byte
	ObjectKey string
}

// StreamStats reports plaintext and encoded stream measurements computed while
// streaming.
type StreamStats struct {
	PlainSHA256 string
	PlainSize   int64
	EncodedSize int64
}

// EncodeStream streams src into dst wrapped in the BKG1 envelope, optionally
// compressing with zstd and/or encrypting with chunked AES-256-GCM.
func EncodeStream(dst io.Writer, src io.Reader, opts EncodeOptions) (StreamStats, error) {
	if dst == nil {
		return StreamStats{}, errors.New("encode BKG1: nil destination writer")
	}
	if src == nil {
		return StreamStats{}, errors.New("encode BKG1: nil source reader")
	}

	chunkSize := opts.ChunkSize
	if chunkSize == 0 {
		chunkSize = DefaultChunkSize
	}
	if chunkSize > MaxChunkSize {
		return StreamStats{}, fmt.Errorf("encode BKG1: chunk size %d exceeds maximum %d", chunkSize, MaxChunkSize)
	}

	var gcm cipher.AEAD
	if opts.Encrypt {
		var err error
		gcm, err = newAES256GCM(opts.DEK)
		if err != nil {
			return StreamStats{}, fmt.Errorf("encode BKG1: %w", err)
		}
	}

	cw := &countingWriter{w: dst}

	var flags byte
	if opts.Compress {
		flags |= FlagZstd
	}
	if opts.Encrypt {
		flags |= FlagEncrypted
	}

	var hdrBuf [bkg1EncHeaderLen]byte
	copy(hdrBuf[0:4], bkg1Magic)
	hdrBuf[4] = bkg1Version
	hdrBuf[5] = flags
	binary.BigEndian.PutUint32(hdrBuf[6:10], chunkSize)

	hdrLen := bkg1BaseHeaderLen
	var noncePrefix [bkg1NoncePrefixSize]byte
	if opts.Encrypt {
		if _, err := io.ReadFull(rand.Reader, noncePrefix[:]); err != nil {
			return StreamStats{}, fmt.Errorf("encode BKG1: generate nonce prefix: %w", err)
		}
		copy(hdrBuf[10:18], noncePrefix[:])
		hdrLen = bkg1EncHeaderLen
	}
	if err := writeFull(cw, hdrBuf[:hdrLen]); err != nil {
		return StreamStats{}, fmt.Errorf("encode BKG1: write header: %w", err)
	}

	var payloadSink io.Writer = cw
	var encWriter *chunkEncryptWriter
	if opts.Encrypt {
		encWriter = newChunkEncryptWriter(cw, gcm, noncePrefix, opts.ObjectKey, chunkSize)
		payloadSink = encWriter
	}

	var zw *zstd.Encoder
	if opts.Compress {
		var err error
		zw, err = zstd.NewWriter(
			payloadSink,
			zstd.WithEncoderConcurrency(1),
			zstd.WithWindowSize(DefaultChunkSize),
			zstd.WithLowerEncoderMem(true),
			zstd.WithEncoderCRC(true),
		)
		if err != nil {
			return StreamStats{}, fmt.Errorf("encode BKG1: init zstd encoder: %w", err)
		}
		defer func() {
			if zw != nil {
				_ = zw.Close()
			}
		}()
		payloadSink = zw
	}

	hashReader := &countingHashReader{r: src, h: sha256.New()}
	copyBuf := make([]byte, streamCopyBufSize)
	if _, err := io.CopyBuffer(payloadSink, hashReader, copyBuf); err != nil {
		return StreamStats{}, fmt.Errorf("encode BKG1: stream payload: %w", err)
	}

	if zw != nil {
		err := zw.Close()
		zw = nil
		if err != nil {
			return StreamStats{}, fmt.Errorf("encode BKG1: close zstd encoder: %w", err)
		}
	}
	if encWriter != nil {
		if err := encWriter.Close(); err != nil {
			return StreamStats{}, fmt.Errorf("encode BKG1: close frame writer: %w", err)
		}
	}

	return StreamStats{
		PlainSHA256: hex.EncodeToString(hashReader.h.Sum(nil)),
		PlainSize:   hashReader.n,
		EncodedSize: cw.n,
	}, nil
}

// DecodeStream verifies and decodes a BKG1 stream from src into dst, computing
// PlainSHA256, PlainSize, and EncodedSize while streaming.
func DecodeStream(dst io.Writer, src io.Reader, opts DecodeOptions) (StreamStats, error) {
	if dst == nil {
		return StreamStats{}, errors.New("decode BKG1: nil destination writer")
	}
	if src == nil {
		return StreamStats{}, errors.New("decode BKG1: nil source reader")
	}

	cr := &countingReader{r: src}

	var baseHdr [bkg1BaseHeaderLen]byte
	if _, err := io.ReadFull(cr, baseHdr[:]); err != nil {
		return StreamStats{}, fmt.Errorf("decode BKG1: read header: %w", err)
	}
	if string(baseHdr[0:4]) != bkg1Magic {
		return StreamStats{}, errors.New("decode BKG1: invalid magic")
	}
	if baseHdr[4] != bkg1Version {
		return StreamStats{}, fmt.Errorf("decode BKG1: unsupported version %#x", baseHdr[4])
	}

	flags := baseHdr[5]
	if flags&^(FlagZstd|FlagEncrypted) != 0 {
		return StreamStats{}, fmt.Errorf("decode BKG1: unsupported flags %#x", flags)
	}

	chunkSize := binary.BigEndian.Uint32(baseHdr[6:10])
	if chunkSize == 0 || chunkSize > MaxChunkSize {
		return StreamStats{}, fmt.Errorf("decode BKG1: invalid chunk size %d", chunkSize)
	}

	compressed := flags&FlagZstd != 0
	encrypted := flags&FlagEncrypted != 0

	var bodyReader io.Reader = cr
	var frameDec *frameDecryptReader
	if encrypted {
		gcm, err := newAES256GCM(opts.DEK)
		if err != nil {
			return StreamStats{}, fmt.Errorf("decode BKG1: %w", err)
		}
		var noncePrefix [bkg1NoncePrefixSize]byte
		if _, err := io.ReadFull(cr, noncePrefix[:]); err != nil {
			return StreamStats{}, fmt.Errorf("decode BKG1: read nonce prefix: %w", err)
		}
		frameDec = newFrameDecryptReader(cr, gcm, noncePrefix, opts.ObjectKey, chunkSize)
		bodyReader = frameDec
	} else if len(opts.DEK) > 0 {
		return StreamStats{}, errors.New("decode BKG1: stream is unencrypted, but DEK was provided")
	}

	plainSink := &countingHashWriter{w: dst, h: sha256.New()}
	copyBuf := make([]byte, streamCopyBufSize)

	if compressed {
		zr, err := zstd.NewReader(
			bodyReader,
			zstd.WithDecoderConcurrency(1),
			zstd.WithDecoderLowmem(true),
			zstd.WithDecoderMaxWindow(MaxChunkSize),
		)
		if err != nil {
			return StreamStats{}, fmt.Errorf("decode BKG1: init zstd decoder: %w", err)
		}
		defer zr.Close()

		if _, err := io.CopyBuffer(plainSink, zr, copyBuf); err != nil {
			return StreamStats{}, fmt.Errorf("decode BKG1: decompress stream: %w", err)
		}
		if frameDec != nil {
			if err := drainEmptyEncryptedFinal(frameDec); err != nil {
				return StreamStats{}, err
			}
			if frameDec.plainBytes == 0 {
				return StreamStats{}, errors.New("decode BKG1: empty encrypted zstd stream")
			}
		} else {
			if cr.n <= bkg1BaseHeaderLen {
				return StreamStats{}, errors.New("decode BKG1: truncated zstd stream")
			}
			if err := verifyExactEOF(cr); err != nil {
				return StreamStats{}, err
			}
		}
	} else {
		if _, err := io.CopyBuffer(plainSink, bodyReader, copyBuf); err != nil {
			return StreamStats{}, fmt.Errorf("decode BKG1: read stream: %w", err)
		}
		if frameDec != nil && !frameDec.finished {
			return StreamStats{}, fmt.Errorf("decode BKG1: truncated stream (missing final frame): %w", io.ErrUnexpectedEOF)
		}
	}

	return StreamStats{
		PlainSHA256: hex.EncodeToString(plainSink.h.Sum(nil)),
		PlainSize:   plainSink.n,
		EncodedSize: cr.n,
	}, nil
}

func drainEmptyEncryptedFinal(f *frameDecryptReader) error {
	var probe [1]byte
	for !f.finished {
		n, err := f.Read(probe[:])
		if n > 0 {
			return errors.New("decode BKG1: unexpected trailing payload after zstd stream")
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("decode BKG1: verify final frame: %w", err)
		}
	}
	if !f.finished {
		return fmt.Errorf("decode BKG1: truncated stream (missing final frame): %w", io.ErrUnexpectedEOF)
	}
	return nil
}

func verifyExactEOF(r io.Reader) error {
	var probe [1]byte
	n, err := r.Read(probe[:])
	if n > 0 {
		return errors.New("decode BKG1: trailing bytes after end of stream")
	}
	if err != nil && err != io.EOF {
		return fmt.Errorf("decode BKG1: verify EOF: %w", err)
	}
	return nil
}

type chunkEncryptWriter struct {
	w         io.Writer
	aead      cipher.AEAD
	objectKey string
	chunkSize uint32
	chunkIdx  uint64
	buf       []byte
	frameBuf  []byte
	nonce     [12]byte
	aadBuf    []byte
	closed    bool
}

func newChunkEncryptWriter(w io.Writer, aead cipher.AEAD, noncePrefix [bkg1NoncePrefixSize]byte, objectKey string, chunkSize uint32) *chunkEncryptWriter {
	cw := &chunkEncryptWriter{
		w:         w,
		aead:      aead,
		objectKey: objectKey,
		chunkSize: chunkSize,
		buf:       make([]byte, 0, chunkSize),
		frameBuf:  make([]byte, frameHeaderLen+int(chunkSize)+aead.Overhead()),
		aadBuf:    make([]byte, 0, len("bkg1:")+len(objectKey)+32),
	}
	copy(cw.nonce[:bkg1NoncePrefixSize], noncePrefix[:])
	return cw
}

func (c *chunkEncryptWriter) Write(p []byte) (int, error) {
	if c.closed {
		return 0, errors.New("write to closed BKG1 frame writer")
	}
	total := 0
	for len(p) > 0 {
		// Hold a full chunk until either additional data arrives (marking it
		// non-final) or Close() seals it directly as the :final frame.
		if len(c.buf) == int(c.chunkSize) {
			if err := c.flushFrame(false); err != nil {
				return total, err
			}
		}
		avail := int(c.chunkSize) - len(c.buf)
		n := min(avail, len(p))
		c.buf = append(c.buf, p[:n]...)
		p = p[n:]
		total += n
	}
	return total, nil
}

func (c *chunkEncryptWriter) Close() error {
	if c.closed {
		return nil
	}
	c.closed = true
	return c.flushFrame(true)
}

func (c *chunkEncryptWriter) flushFrame(isFinal bool) error {
	if c.chunkIdx > math.MaxUint32 {
		return errors.New("BKG1 chunk index overflow")
	}

	binary.BigEndian.PutUint32(c.nonce[8:12], uint32(c.chunkIdx))
	c.aadBuf = appendBKG1AAD(c.aadBuf, c.objectKey, c.chunkIdx, isFinal)

	ctLen := len(c.buf) + c.aead.Overhead()
	binary.BigEndian.PutUint32(c.frameBuf[0:4], uint32(ctLen))
	if isFinal {
		c.frameBuf[4] = frameFlagFinal
	} else {
		c.frameBuf[4] = 0
	}

	sealed := c.aead.Seal(c.frameBuf[frameHeaderLen:frameHeaderLen], c.nonce[:], c.buf, c.aadBuf)
	if err := writeFull(c.w, c.frameBuf[:frameHeaderLen+len(sealed)]); err != nil {
		return err
	}

	c.buf = c.buf[:0]
	c.chunkIdx++
	return nil
}

type frameDecryptReader struct {
	r          io.Reader
	aead       cipher.AEAD
	objectKey  string
	chunkSize  uint32
	chunkIdx   uint64
	finished   bool
	plainBytes int64
	buf        []byte
	cipherBuf  []byte
	nonce      [12]byte
	aadBuf     []byte
}

func newFrameDecryptReader(r io.Reader, aead cipher.AEAD, noncePrefix [bkg1NoncePrefixSize]byte, objectKey string, chunkSize uint32) *frameDecryptReader {
	fr := &frameDecryptReader{
		r:         r,
		aead:      aead,
		objectKey: objectKey,
		chunkSize: chunkSize,
		cipherBuf: make([]byte, int(chunkSize)+aead.Overhead()),
		aadBuf:    make([]byte, 0, len("bkg1:")+len(objectKey)+32),
	}
	copy(fr.nonce[:bkg1NoncePrefixSize], noncePrefix[:])
	return fr
}

func (f *frameDecryptReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(f.buf) > 0 {
		n := copy(p, f.buf)
		f.buf = f.buf[n:]
		return n, nil
	}
	if f.finished {
		return 0, io.EOF
	}

	var fhdr [frameHeaderLen]byte
	if _, err := io.ReadFull(f.r, fhdr[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return 0, fmt.Errorf("truncated BKG1 stream (missing final frame): %w", io.ErrUnexpectedEOF)
		}
		return 0, fmt.Errorf("read BKG1 frame header: %w", err)
	}

	frameLen := binary.BigEndian.Uint32(fhdr[0:4])
	frameFlags := fhdr[4]
	if frameFlags&^frameFlagFinal != 0 {
		return 0, fmt.Errorf("invalid BKG1 frame flags %#x", frameFlags)
	}
	isFinal := frameFlags&frameFlagFinal != 0

	overhead := uint32(f.aead.Overhead())
	maxFrameLen := f.chunkSize + overhead
	if frameLen < overhead || frameLen > maxFrameLen {
		return 0, fmt.Errorf("invalid BKG1 frame length %d (allowed %d..%d)", frameLen, overhead, maxFrameLen)
	}
	if f.chunkIdx > math.MaxUint32 {
		return 0, errors.New("BKG1 chunk index overflow")
	}

	ct := f.cipherBuf[:frameLen]
	if _, err := io.ReadFull(f.r, ct); err != nil {
		if errors.Is(err, io.EOF) {
			return 0, fmt.Errorf("truncated BKG1 frame %d: %w", f.chunkIdx, io.ErrUnexpectedEOF)
		}
		return 0, fmt.Errorf("read BKG1 frame %d: %w", f.chunkIdx, err)
	}

	binary.BigEndian.PutUint32(f.nonce[8:12], uint32(f.chunkIdx))
	f.aadBuf = appendBKG1AAD(f.aadBuf, f.objectKey, f.chunkIdx, isFinal)

	plain, err := f.aead.Open(ct[:0], f.nonce[:], ct, f.aadBuf)
	if err != nil {
		return 0, fmt.Errorf("authenticate BKG1 frame %d: %w", f.chunkIdx, err)
	}
	if !isFinal && len(plain) == 0 {
		return 0, errors.New("empty non-final BKG1 frame")
	}

	f.chunkIdx++
	f.plainBytes += int64(len(plain))

	if isFinal {
		f.finished = true
		if err := verifyExactEOF(f.r); err != nil {
			return 0, err
		}
		if len(plain) == 0 {
			return 0, io.EOF
		}
	}

	n := copy(p, plain)
	f.buf = plain[n:]
	return n, nil
}

func appendBKG1AAD(dst []byte, objectKey string, chunkIdx uint64, isFinal bool) []byte {
	dst = append(dst[:0], "bkg1:"...)
	dst = append(dst, objectKey...)
	dst = append(dst, ':')
	dst = strconv.AppendUint(dst, chunkIdx, 10)
	if isFinal {
		dst = append(dst, ":final"...)
	}
	return dst
}

func writeFull(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

type countingHashReader struct {
	r io.Reader
	h hash.Hash
	n int64
}

func (c *countingHashReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.n += int64(n)
		_, _ = c.h.Write(p[:n])
	}
	return n, err
}

type countingHashWriter struct {
	w io.Writer
	h hash.Hash
	n int64
}

func (c *countingHashWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if n > 0 {
		c.n += int64(n)
		_, _ = c.h.Write(p[:n])
	}
	return n, err
}
