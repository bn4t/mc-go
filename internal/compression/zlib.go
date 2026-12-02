package compression

import (
	"bytes"
	"compress/zlib"
	"sync"
)

type deflater struct {
	output bytes.Buffer
	writer *zlib.Writer
}

var deflaters = sync.Pool{
	New: func() any {
		d := new(deflater)
		d.writer = zlib.NewWriter(&d.output)
		return d
	},
}

// Deflate compresses parts into one zlib stream. The caller owns the result.
func Deflate(parts ...[]byte) ([]byte, error) {
	d := deflaters.Get().(*deflater)
	defer func() {
		// Keep the writer workspace in the pool and leave the output's
		// backing array with the caller.
		d.output = bytes.Buffer{}
		deflaters.Put(d)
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
