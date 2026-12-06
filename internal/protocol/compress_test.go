package protocol

import (
	"bytes"
	"errors"
	"io"
	"strconv"
	"testing"
)

func framed(t *testing.T, threshold int32, id int32, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := NewWriter(&buf)
	w.SetThreshold(threshold)
	if err := w.WritePacket(id, data); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUncompressedPassthrough(t *testing.T) {
	raw := framed(t, -1, 0x02, []byte{1, 2, 3})
	r := NewReader(bytes.NewReader(raw))
	p, err := r.ReadPacket()
	if err != nil || p.ID != 0x02 || len(p.Data) != 3 {
		t.Fatalf("got %+v, err %v", p, err)
	}
}

func TestSmallPacketStaysRaw(t *testing.T) {
	raw := framed(t, 256, 0x02, []byte{9})
	r := NewReader(bytes.NewReader(raw))
	r.SetThreshold(256)
	p, err := r.ReadPacket()
	if err != nil || p.ID != 0x02 || len(p.Data) != 1 || p.Data[0] != 9 {
		t.Fatalf("got %+v, err %v", p, err)
	}
}

func TestLargePacketRoundTrip(t *testing.T) {
	data := bytes.Repeat([]byte("abcdefgh"), 100) // 800 bytes, compressible
	raw := framed(t, 256, 0x07, data)
	if len(raw) >= 800 {
		t.Fatalf("expected compression to shrink 800 bytes, frame = %d", len(raw))
	}
	r := NewReader(bytes.NewReader(raw))
	r.SetThreshold(256)
	p, err := r.ReadPacket()
	if err != nil || p.ID != 0x07 || !bytes.Equal(p.Data, data) {
		t.Fatalf("id=%#x len=%d err=%v", p.ID, len(p.Data), err)
	}
}

func TestDeflateResultsRemainIndependent(t *testing.T) {
	for _, marker := range []string{"first", "second", "third", "fourth"} {
		t.Run(marker, func(t *testing.T) {
			t.Parallel()
			inputs := [][]byte{
				bytes.Repeat([]byte(marker), 1000),
				bytes.Repeat([]byte(marker+" again"), 400),
			}
			outputs := make([][]byte, len(inputs))
			for i, input := range inputs {
				var err error
				outputs[i], err = Deflate(input)
				if err != nil {
					t.Fatalf("compress payload %d: %v", i, err)
				}
			}
			for i, output := range outputs {
				decoded, err := Inflate(output, int32(len(inputs[i])))
				if err != nil || !bytes.Equal(decoded, inputs[i]) {
					t.Fatalf("payload %d changed after reuse: decoded length %d, error %v", i, len(decoded), err)
				}
			}
		})
	}
}

func TestThresholdBoundary(t *testing.T) {
	// Body = id varint + data. id 0x00 -> 1 byte, so with
	// threshold 5 a 4-byte data payload (body 5) must compress
	// while a 3-byte payload (body 4) stays raw.
	small := framed(t, 5, 0x00, []byte{1, 2, 3})    // body 4
	large := framed(t, 5, 0x00, []byte{1, 2, 3, 4}) // body 5
	rs := NewReader(bytes.NewReader(small))
	rs.SetThreshold(5)
	if _, err := rs.ReadPacket(); err != nil {
		t.Fatalf("small: %v", err)
	}
	rl := NewReader(bytes.NewReader(large))
	rl.SetThreshold(5)
	p, err := rl.ReadPacket()
	if err != nil || len(p.Data) != 4 {
		t.Fatalf("large: %+v err %v", p, err)
	}
	// Wire check: compressed frames carry nonzero data-length.
	r := bytes.NewReader(large)
	if _, err := ReadVarInt(r); err != nil { // length
		t.Fatal(err)
	}
	if dl, err := ReadVarInt(r); err != nil || dl == 0 {
		t.Fatalf("data length = %d, err %v (want nonzero)", dl, err)
	}
}

func TestPacketFramingWithMultiByteID(t *testing.T) {
	const id = 300
	for _, threshold := range []int32{-1, 4, 5} {
		for _, payload := range [][]byte{nil, {0x11, 0x22}} {
			wire := bytes.NewReader(framed(t, threshold, id, payload))
			if length, err := ReadVarInt(wire); err != nil || int(length) != wire.Len() {
				t.Fatalf("threshold %d: frame length %d, remaining %d, error %v", threshold, length, wire.Len(), err)
			}
			want := append([]byte{0xac, 0x02}, payload...)
			dataLen := int32(0)
			if threshold >= 0 {
				var err error
				dataLen, err = ReadVarInt(wire)
				compressed := len(want) >= int(threshold)
				if err != nil || compressed != (dataLen > 0) {
					t.Fatalf("threshold %d: data length %d, error %v", threshold, dataLen, err)
				}
			}
			body, err := io.ReadAll(wire)
			if err != nil {
				t.Fatal(err)
			}
			if dataLen > 0 {
				body, err = Inflate(body, dataLen)
			}
			if err != nil || !bytes.Equal(body, want) {
				t.Fatalf("threshold %d: body %x, error %v, want %x", threshold, body, err, want)
			}
		}
	}
}

func TestCorruptDeflateFails(t *testing.T) {
	raw := framed(t, 1, 0x01, bytes.Repeat([]byte{7}, 64))
	raw[len(raw)-1] ^= 0xFF // corrupt trailer
	r := NewReader(bytes.NewReader(raw))
	r.SetThreshold(1)
	if _, err := r.ReadPacket(); err == nil {
		t.Fatal("expected error for corrupt stream")
	}
}

func TestDeflateRetainsIndependentFrames(t *testing.T) {
	const frames = 16
	for worker := range 8 {
		t.Run(strconv.Itoa(worker), func(t *testing.T) {
			t.Parallel()
			var compressed [frames][]byte
			for i := range frames {
				body := bytes.Repeat([]byte{byte(worker), byte(i)}, 1024+i)
				frame, err := Deflate(body)
				if err != nil {
					t.Fatal(err)
				}
				compressed[i] = frame
			}
			for i, frame := range compressed {
				want := bytes.Repeat([]byte{byte(worker), byte(i)}, 1024+i)
				got, err := Inflate(frame, int32(len(want)))
				if err != nil || !bytes.Equal(got, want) {
					t.Fatalf("frame %d: got %d bytes, want %d, error %v", i, len(got), len(want), err)
				}
			}
		})
	}
}

func TestPacketFrameSizeLimits(t *testing.T) {
	for _, tc := range []struct {
		name      string
		threshold int32
		maxData   int
	}{
		{"plain", -1, MaxPacketLen - 1},
		{"compression_header_raw", MaxInflatedLen, MaxPacketLen - 2},
		{"inflated", 0, MaxInflatedLen - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var conn bytes.Buffer
			writer := NewWriter(&conn)
			writer.SetThreshold(tc.threshold)
			payload := bytes.Repeat([]byte{91}, tc.maxData+1)
			if err := writer.WritePacket(7, payload); !errors.Is(err, ErrPacketTooLarge) || conn.Len() != 0 {
				t.Fatalf("oversize write returned %v and emitted %d bytes", err, conn.Len())
			}
			payload = payload[:tc.maxData]
			if err := writer.WritePacket(7, payload); err != nil {
				t.Fatal(err)
			}
			reader := NewReader(&conn)
			reader.SetThreshold(tc.threshold)
			packet, err := reader.ReadPacket()
			if err != nil || packet.ID != 7 || !bytes.Equal(packet.Data, payload) || conn.Len() != 0 {
				t.Fatalf("maximum frame: packet 0x%x, %d data bytes, %d remaining bytes, error %v",
					packet.ID, len(packet.Data), conn.Len(), err)
			}
		})
	}
}
