package protocol

import (
	"bytes"
	"compress/zlib"
	"errors"
	"io"
	"sync"
)

// MaxInflatedLen caps a single decompressed packet body (8 MiB).
const MaxInflatedLen = 8 << 20

var ErrInflateMismatch = errors.New("inflated length mismatch")

type packetDeflater struct {
	output bytes.Buffer
	writer *zlib.Writer
}

var packetDeflaters = sync.Pool{
	New: func() any {
		d := new(packetDeflater)
		d.writer = zlib.NewWriter(&d.output)
		return d
	},
}

// Deflate zlib-compresses body.
func Deflate(body []byte) ([]byte, error) {
	return deflateParts(body)
}

func deflateParts(parts ...[]byte) ([]byte, error) {
	d := packetDeflaters.Get().(*packetDeflater)
	defer func() {
		// The caller owns the output and may still be writing it to a socket.
		d.output = bytes.Buffer{}
		packetDeflaters.Put(d)
	}()
	d.writer.Reset(&d.output)
	for _, part := range parts {
		if _, err := d.writer.Write(part); err != nil {
			return nil, err
		}
	}
	if err := d.writer.Close(); err != nil {
		return nil, err
	}
	return d.output.Bytes(), nil
}

// Inflate zlib-decompresses body, expecting dataLen bytes out.
func Inflate(body []byte, dataLen int32) ([]byte, error) {
	r, err := zlib.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	out, err := io.ReadAll(io.LimitReader(r, int64(dataLen)+1))
	if err != nil {
		return nil, err
	}
	if int32(len(out)) != dataLen {
		return nil, ErrInflateMismatch
	}
	return out, nil
}
