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

// Each worker owns a writer, as independent Java connections do.
func BenchmarkWritePacketsParallel(b *testing.B) {
	payload := bytes.Repeat([]byte("synthetic column payload "), 2048)
	for _, tc := range []struct {
		name      string
		threshold int32
	}{
		{"uncompressed", -1},
		{"compressed", 256},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(payload)))
			b.RunParallel(func(pb *testing.PB) {
				w := NewWriter(io.Discard)
				w.SetThreshold(tc.threshold)
				for pb.Next() {
					if err := w.WritePacket(5, payload); err != nil {
						b.Error(err)
						return
					}
				}
			})
		})
	}
}
