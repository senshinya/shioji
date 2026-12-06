package protocol

import (
	"errors"
	"fmt"
	"sync"

	"github.com/klauspost/compress/zstd"
)

const (
	// CompressZstd identifies optional per-frame Zstd wire compression
	// negotiated during hello/welcome handshake.
	CompressZstd = "zstd"

	// frameFlagZstd occupies the MSB of the 4-byte frame length header.
	// Uncompressed frames are capped at MaxFrame (1 MiB = 0x00100000), so
	// bit 31 is always 0 on legacy peers and unnegotiated codecs.
	frameFlagZstd uint32 = 1 << 31

	// zstdMinBytes avoids compression overhead on small control frames.
	zstdMinBytes = 256

	// zstdWindowSize bounds per-codec memory so iOS/iPadOS memory pressure stays low.
	zstdWindowSize = 256 << 10

	// zstdMaxUnpacked bounds decompressed JSON frame size to defend against zip bombs.
	zstdMaxUnpacked = 4 << 20
)

var (
	zstdEncPool = sync.Pool{
		New: func() any {
			enc, err := zstd.NewWriter(nil,
				zstd.WithEncoderLevel(zstd.SpeedFastest),
				zstd.WithEncoderConcurrency(1),
				zstd.WithWindowSize(zstdWindowSize),
				zstd.WithEncoderCRC(false),
			)
			if err != nil {
				return nil
			}
			return enc
		},
	}
	zstdDecPool = sync.Pool{
		New: func() any {
			dec, err := zstd.NewReader(nil,
				zstd.WithDecoderConcurrency(1),
				zstd.WithDecoderMaxMemory(zstdMaxUnpacked),
				zstd.WithDecoderMaxWindow(zstdWindowSize),
			)
			if err != nil {
				return nil
			}
			return dec
		},
	}
	frameBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 8<<10)
			return &b
		},
	}
)

func getFrameBuf(minCap int) *[]byte {
	bp := frameBufPool.Get().(*[]byte)
	if cap(*bp) < minCap {
		b := make([]byte, 0, minCap)
		*bp = b
	} else {
		*bp = (*bp)[:0]
	}
	return bp
}

func putFrameBuf(bp *[]byte) {
	if bp == nil {
		return
	}
	// Avoid pinning huge buffers in the pool after large snapshot/history frames.
	if cap(*bp) > 128<<10 {
		return
	}
	*bp = (*bp)[:0]
	frameBufPool.Put(bp)
}

func compressZstdPayload(src []byte, dst []byte) ([]byte, bool) {
	if len(src) < zstdMinBytes {
		return nil, false
	}
	enc, _ := zstdEncPool.Get().(*zstd.Encoder)
	if enc == nil {
		return nil, false
	}
	defer zstdEncPool.Put(enc)
	out := enc.EncodeAll(src, dst[:0])
	if len(out) >= len(src)-16 {
		return nil, false
	}
	return out, true
}

func decompressZstdPayload(src []byte, maxSize int) ([]byte, error) {
	dec, _ := zstdDecPool.Get().(*zstd.Decoder)
	if dec == nil {
		return nil, errors.New("zstd decoder unavailable")
	}
	defer zstdDecPool.Put(dec)
	out, err := dec.DecodeAll(src, nil)
	if err != nil {
		return nil, fmt.Errorf("zstd decode: %w", err)
	}
	if len(out) > maxSize {
		return nil, fmt.Errorf("decompressed frame exceeds %d bytes", maxSize)
	}
	return out, nil
}
