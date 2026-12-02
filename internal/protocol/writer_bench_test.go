package protocol

import (
	"bytes"
	"io"
	"math/rand"
	"testing"
)

func BenchmarkWriteCompressedPacket(b *testing.B) {
	repetitive := bytes.Repeat([]byte("synthetic packet payload "), 2048)
	random := make([]byte, len(repetitive))
	_, _ = rand.New(rand.NewSource(1)).Read(random)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"small", repetitive[:1024]},
		{"repetitive", repetitive},
		{"incompressible", random},
	} {
		b.Run(tc.name, func(b *testing.B) {
			w := NewWriter(io.Discard)
			w.SetThreshold(256)
			b.ReportAllocs()
			b.SetBytes(int64(len(tc.data)))
			for b.Loop() {
				if err := w.WritePacket(5, tc.data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
