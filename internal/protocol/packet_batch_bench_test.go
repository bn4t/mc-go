package protocol

import (
	"bytes"
	"io"
	"net"
	"testing"
)

type countBatchWrites struct {
	net.Conn
	writes int
}

func (w *countBatchWrites) Write(p []byte) (int, error) {
	w.writes++
	return w.Conn.Write(p)
}

// One compressed opening batch per operation on a persistent loopback
// connection. The peer continuously drains the stream, without rendering.
func BenchmarkChunkBatchLoopback(b *testing.B) {
	body := bytes.Repeat([]byte("synthetic column payload "), 2048)
	packets := []Packet{{ID: 12}}
	for range 9 {
		packets = append(packets, Packet{ID: 45, Data: body})
	}
	packets = append(packets, Packet{ID: 11, Data: []byte{9}})
	for _, mode := range []string{"individual", "grouped"} {
		b.Run(mode, func(b *testing.B) {
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				b.Fatal(err)
			}
			defer listener.Close()
			sender, err := net.Dial("tcp4", listener.Addr().String())
			if err != nil {
				b.Fatal(err)
			}
			defer sender.Close()
			receiver, err := listener.Accept()
			if err != nil {
				b.Fatal(err)
			}
			defer receiver.Close()
			drained := make(chan error, 1)
			go func() {
				_, err := io.Copy(io.Discard, receiver)
				drained <- err
			}()
			sink := &countBatchWrites{Conn: sender}
			w := NewWriter(sink)
			w.SetThreshold(256)
			b.ReportAllocs()
			b.SetBytes(int64(9 * len(body)))
			for b.Loop() {
				if mode == "grouped" {
					if err := w.WriteBatch(packets); err != nil {
						b.Fatal(err)
					}
				} else {
					for _, p := range packets {
						if err := w.WritePacket(p.ID, p.Data); err != nil {
							b.Fatal(err)
						}
					}
				}
			}
			b.ReportMetric(float64(sink.writes)/float64(b.N), "writes/op")
			if err := sender.Close(); err != nil {
				b.Fatal(err)
			}
			if err := <-drained; err != nil {
				b.Fatal(err)
			}
		})
	}
}
