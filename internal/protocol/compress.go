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

var deflaters = sync.Pool{
	New: func() any { return zlib.NewWriter(io.Discard) },
}

// Deflate zlib-compresses body.
func Deflate(body []byte) ([]byte, error) {
	var buf bytes.Buffer
	w := deflaters.Get().(*zlib.Writer)
	w.Reset(&buf)
	defer func() {
		// Release the destination so the pool does not retain packet bytes.
		w.Reset(io.Discard)
		deflaters.Put(w)
	}()
	if _, err := w.Write(body); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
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
