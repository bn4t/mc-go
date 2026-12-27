package protocol

import (
	"bytes"
	"testing"
)

func TestBufferedLong(t *testing.T) {
	const id = 28
	const token int64 = -9223372036854775808
	var echo Buffer
	echo.Long(token)
	for _, threshold := range []int32{-1, 0, 1, 256} {
		var stream countedStream
		w := NewWriter(&stream)
		w.SetThreshold(threshold)
		packets := []Packet{
			{ID: 3}, {ID: 4, Data: make([]byte, 167)}, {ID: 127}, {ID: id, Data: echo.Bytes()}, {ID: 2},
		}
		for _, p := range packets {
			if err := w.WritePacket(p.ID, p.Data); err != nil {
				t.Fatal(err)
			}
		}
		r := NewReader(&stream)
		r.SetServerboundThreshold(threshold)
		if r.BufferedLong(id, token) {
			t.Fatal("unbuffered")
		}
		r.EnableReadAhead()
		if r.BufferedLong(id, token) || stream.reads != 0 {
			t.Fatal("unexpected read")
		}
		want := threshold < 0 || threshold > 9
		for i, p := range packets {
			before := stream.reads
			if got := r.BufferedLong(id, token); got != (i >= 1 && i <= 3 && want) {
				t.Fatal(threshold, i, "found", got)
			}
			if r.BufferedLong(id, token+1) || r.BufferedLong(8, token) || stream.reads != before {
				t.Fatal("changed stream")
			}
			next, err := r.ReadPacket()
			if err != nil || next.ID != p.ID || !bytes.Equal(next.Data, p.Data) {
				t.Fatalf("threshold %d packet %d: %v, %v", threshold, i, next, err)
			}
		}
	}
}

func TestBufferedLongPrefix(t *testing.T) {
	full := []byte{9, 28, 0, 0, 0, 0, 0, 0, 0, 2}
	check := func(data []byte, want bool) {
		t.Helper()
		raw := append([]byte{1, 3}, data...)
		r := NewReader(bytes.NewReader(raw))
		r.EnableReadAhead()
		if _, err := r.ReadPacket(); err != nil {
			t.Fatal(err)
		}
		if got := r.BufferedLong(28, 2); got != want {
			t.Fatalf("%x: got %v", data, got)
		}
		if r.buffered.Buffered() != len(data) {
			t.Fatal("consumed bytes")
		}
		r.lengthN = 1
		if r.BufferedLong(28, 2) {
			t.Fatal("interrupted header")
		}
		r.lengthN = 0
		r.frame = []byte{1, 2}
		if r.BufferedLong(28, 2) {
			t.Fatal("interrupted body")
		}
	}
	for i := 0; i <= len(full); i++ {
		check(full[:i], i == len(full))
	}
	check(append([]byte{1, 4, 1, 7}, full...), true)
	for _, bad := range [][]byte{{0}, {0x80}, {0x81, 0x80, 0x80, 0, 2}, {1, 0x80}, {1, 28}, {9, 28, 0, 0, 0, 0, 0, 0, 0, 1}, {10, 28, 0, 0, 0, 0, 0, 0, 0, 2, 0}} {
		check(append(bad, full...), false)
	}
	// These bytes resemble a matching packet but belong to another body.
	check(append([]byte{11, 4}, full...), false)
}
