package protocol

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"
)

type repeatReader struct {
	data []byte
	pos  int
}

func (r *repeatReader) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		copied := copy(p[n:], r.data[r.pos:])
		n += copied
		r.pos += copied
		if r.pos == len(r.data) {
			r.pos = 0
		}
	}
	return n, nil
}

func BenchmarkWritePacket(b *testing.B) {
	smallMove := make([]byte, 14) // typical tracked entity move/rot body
	for i := range smallMove {
		smallMove[i] = byte(i + 1)
	}
	mediumComp := bytes.Repeat([]byte("chunk-section-data-"), 64) // ~1.2 KiB

	cases := []struct {
		name      string
		threshold int32
		id        int32
		data      []byte
	}{
		{"small_uncompressed", -1, 0x2f, smallMove},
		{"small_below_threshold", 256, 0x2f, smallMove},
		{"medium_compressed", 256, 0x27, mediumComp},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			w := NewWriter(io.Discard)
			w.SetThreshold(tc.threshold)
			b.ReportAllocs()
			b.SetBytes(int64(len(tc.data)))
			for b.Loop() {
				if err := w.WritePacket(tc.id, tc.data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkWriteBatch(b *testing.B) {
	smallMove := make([]byte, 14)
	for i := range smallMove {
		smallMove[i] = byte(i + 1)
	}
	smallBatch := make([]Packet, 16)
	for i := range smallBatch {
		smallBatch[i] = Packet{ID: 0x2f, Data: smallMove}
	}
	singleBatch := []Packet{{ID: 0x2f, Data: smallMove}}

	chunkPayload := bytes.Repeat([]byte("synthetic column payload "), 128) // 3.2 KiB
	chunkBatch := make([]Packet, 0, 10)
	chunkBatch = append(chunkBatch, Packet{ID: 12})
	for range 8 {
		chunkBatch = append(chunkBatch, Packet{ID: 45, Data: chunkPayload})
	}
	chunkBatch = append(chunkBatch, Packet{ID: 11, Data: []byte{8}})

	cases := []struct {
		name      string
		threshold int32
		packets   []Packet
	}{
		{"single_small", 256, singleBatch},
		{"16_small_uncompressed", -1, smallBatch},
		{"16_small_threshold256", 256, smallBatch},
		{"chunk_batch_compressed", 256, chunkBatch},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			w := NewWriter(io.Discard)
			w.SetThreshold(tc.threshold)
			var total int64
			for _, p := range tc.packets {
				total += int64(len(p.Data))
			}
			b.ReportAllocs()
			b.SetBytes(total)
			for b.Loop() {
				if err := w.WriteBatch(tc.packets); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkWritePacketLoopbackDeadline(b *testing.B) {
	payload := make([]byte, 14)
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

	b.Run("uncached_per_write", func(b *testing.B) {
		w := NewWriter(sender)
		w.SetThreshold(256)
		var deadlines int
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			if err := sender.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
				b.Fatal(err)
			}
			deadlines++
			if err := w.WritePacket(0x2f, payload); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(float64(deadlines)/float64(b.N), "deadlines/op")
	})

	b.Run("amortized_5s", func(b *testing.B) {
		var deadlines int
		w := NewWriter(sender)
		w.SetThreshold(256)
		w.SetWriteDeadlineSetter(deadlineFunc(func(dl time.Time) error {
			deadlines++
			return sender.SetWriteDeadline(dl)
		}))
		if err := w.SetWriteTimeout(5 * time.Second); err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			if err := w.WritePacket(0x2f, payload); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(float64(deadlines)/float64(b.N), "deadlines/op")
	})

	_ = sender.Close()
	<-drained
}

func BenchmarkSetWriteDeadlineTCP(b *testing.B) {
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

	b.Run("direct_SetWriteDeadline", func(b *testing.B) {
		var calls int
		b.ReportAllocs()
		for b.Loop() {
			if err := sender.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
				b.Fatal(err)
			}
			calls++
		}
		b.ReportMetric(float64(calls)/float64(b.N), "deadlines/op")
	})

	b.Run("amortized_WriteDeadlineCache", func(b *testing.B) {
		var calls int
		cache := NewWriteDeadlineCache(deadlineFunc(func(dl time.Time) error {
			calls++
			return sender.SetWriteDeadline(dl)
		}))
		b.ReportAllocs()
		for b.Loop() {
			if _, err := cache.Refresh(5 * time.Second); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(float64(calls)/float64(b.N), "deadlines/op")
	})
}

func BenchmarkReadPacket(b *testing.B) {
	movePayload := make([]byte, 33) // MovePosRot body
	for i := range movePayload {
		movePayload[i] = byte(i)
	}
	compPayload := bytes.Repeat([]byte("serverbound-payload-"), 32) // 640 B

	buildWire := func(threshold int32, packets []Packet) []byte {
		var buf bytes.Buffer
		w := NewWriter(&buf)
		w.SetThreshold(threshold)
		for _, p := range packets {
			if err := w.WritePacket(p.ID, p.Data); err != nil {
				b.Fatal(err)
			}
		}
		return buf.Bytes()
	}

	cases := []struct {
		name      string
		threshold int32
		buffered  bool
		packets   []Packet
	}{
		{"small_move_buffered", 256, true, []Packet{{ID: 0x1e, Data: movePayload}}},
		{"empty_tickend_buffered", 256, true, []Packet{{ID: 0x0c}}},
		{"mixed_tick_buffered", 256, true, []Packet{{ID: 0x1e, Data: movePayload}, {ID: 0x0c}}},
		{"compressed_buffered", 256, true, []Packet{{ID: 0x15, Data: compPayload}}},
		{"small_move_unbuffered", 256, false, []Packet{{ID: 0x1e, Data: movePayload}}},
	}

	for _, tc := range cases {
		wire := buildWire(tc.threshold, tc.packets)
		b.Run(tc.name, func(b *testing.B) {
			src := &repeatReader{data: wire}
			r := NewReader(src)
			r.SetServerboundThreshold(tc.threshold)
			if tc.buffered {
				r.EnableReadAhead()
			}
			b.ReportAllocs()
			b.SetBytes(int64(len(wire)))
			for b.Loop() {
				for range tc.packets {
					if _, err := r.ReadPacket(); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

func BenchmarkPacketReaderAndBuffer(b *testing.B) {
	var moveBuf Buffer
	moveBuf.Double(123.45)
	moveBuf.Double(64.0)
	moveBuf.Double(-98.75)
	moveBuf.Float(45.5)
	moveBuf.Float(-12.25)
	moveBuf.Byte(1)
	moveData := append([]byte(nil), moveBuf.Bytes()...)

	b.Run("PacketReader_MovePosRot", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			r := NewPacketReader(moveData)
			_, _ = r.Double()
			_, _ = r.Double()
			_, _ = r.Double()
			_, _ = r.Float()
			_, _ = r.Float()
			_, _ = r.Byte()
		}
	})

	b.Run("Buffer_EntityMovePosRot", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			var out Buffer
			out.VarInt(42)
			out.Short(128)
			out.Short(0)
			out.Short(-64)
			out.Byte(90)
			out.Byte(12)
			out.Bool(true)
			_ = out.Bytes()
		}
	})
}
