package protocol

import (
	"bytes"
	"compress/zlib"
	"errors"
	"io"
	"sync"

	"mc-go/internal/compression"
)

// MaxInflatedLen caps a single decompressed packet body (8 MiB).
const MaxInflatedLen = 8 << 20

var ErrInflateMismatch = errors.New("inflated length mismatch")

// Deflate zlib-compresses body.
func Deflate(body []byte) ([]byte, error) {
	return compression.Deflate(body)
}

const maxPooledDeflateCap = 256 << 10

// writerDeflater reuses both its zlib.Writer and its output buffer across
// internal Writer frame emissions. Callers must consume the returned slice
// before releasing the deflater back to the pool.
type writerDeflater struct {
	output bytes.Buffer
	writer *zlib.Writer
	idBuf  [5]byte
}

var writerDeflaters = sync.Pool{
	New: func() any {
		d := new(writerDeflater)
		d.writer = zlib.NewWriter(&d.output)
		return d
	},
}

func acquireWriterDeflater() *writerDeflater {
	d := writerDeflaters.Get().(*writerDeflater)
	d.output.Reset()
	return d
}

func releaseWriterDeflater(d *writerDeflater) {
	if d.output.Cap() > maxPooledDeflateCap {
		d.output = bytes.Buffer{}
	} else {
		d.output.Reset()
	}
	writerDeflaters.Put(d)
}

func (d *writerDeflater) deflateFrame(id int32, data []byte) ([]byte, error) {
	d.output.Reset()
	d.writer.Reset(&d.output)
	packetID := AppendVarInt(d.idBuf[:0], id)
	if _, err := d.writer.Write(packetID); err != nil {
		return nil, err
	}
	if len(data) != 0 {
		if _, err := d.writer.Write(data); err != nil {
			return nil, err
		}
	}
	if err := d.writer.Close(); err != nil {
		return nil, err
	}
	return d.output.Bytes(), nil
}

// A decoder owns its input wrapper. Resetting it to nil releases the
// frame even if the zlib reader keeps the wrapper across calls. No
// packet buffers or output slices are shared between borrowers.
type packetInflater struct {
	src    bytes.Reader
	stream io.ReadCloser
	extra  [1]byte
}

var packetInflaters = sync.Pool{New: func() any { return new(packetInflater) }}

// Inflate zlib-decompresses a packet into caller-owned bytes.
func Inflate(body []byte, dataLen int32) ([]byte, error) {
	if dataLen < 0 || dataLen > MaxInflatedLen {
		return nil, ErrInflateMismatch
	}
	d := packetInflaters.Get().(*packetInflater)
	defer packetInflaters.Put(d)
	return d.decode(body, int(dataLen))
}

func (d *packetInflater) decode(body []byte, size int) ([]byte, error) {
	d.src.Reset(body)
	defer d.src.Reset(nil)
	if d.stream == nil {
		r, err := zlib.NewReader(&d.src)
		if err != nil {
			return nil, err
		}
		d.stream = r
	} else if err := d.stream.(zlib.Resetter).Reset(&d.src, nil); err != nil {
		return nil, err
	}
	defer d.stream.Close()

	// The extra byte detects an overrun. Require a real EOF even after
	// receiving exactly size bytes: a truncated or corrupt trailer must
	// still fail. Grow large outputs only as the stream supplies bytes.
	out := make([]byte, min(size, 8<<10))
	used := 0
	for {
		dst := out[used:]
		if used == size {
			// Keep the length probe separate. A power-of-two output should
			// not require another allocation or copy to verify its trailer.
			dst = d.extra[:]
		}
		n, err := d.stream.Read(dst)
		used += n
		if err != nil && err != io.EOF {
			return nil, err
		}
		if used > size {
			return nil, ErrInflateMismatch
		}
		if err == io.EOF {
			if used != size {
				return nil, ErrInflateMismatch
			}
			return out[:used:used], nil
		}
		if used == len(out) && used < size {
			next := make([]byte, min(size, 2*len(out)))
			copy(next, out)
			out = next
		}
	}
}
