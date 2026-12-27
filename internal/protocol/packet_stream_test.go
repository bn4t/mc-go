package protocol

import (
	"bytes"
	"io"
	"testing"
)

type countedStream struct {
	bytes.Buffer
	reads, writes int
}

func (c *countedStream) Read(p []byte) (int, error)  { c.reads++; return c.Buffer.Read(p) }
func (c *countedStream) Write(p []byte) (int, error) { c.writes++; return c.Buffer.Write(p) }

func TestSmallFrameStream(t *testing.T) {
	var wire countedStream
	w := NewWriter(&wire)
	payload := bytes.Repeat([]byte("small-frame"), 8)
	thresholds := []int32{-1, 1, 1024, -1}
	for i, n := range thresholds {
		w.SetThreshold(n)
		if err := w.WritePacket(0x155+int32(i), payload); err != nil {
			t.Fatal(err)
		}
	}
	if wire.writes != len(thresholds) {
		t.Fatalf("writes=%d want %d", wire.writes, len(thresholds))
	}
	r := NewReader(&wire)
	for i, n := range thresholds {
		r.EnableReadAhead()
		r.SetThreshold(n)
		p, err := r.ReadPacket()
		if err != nil || p.ID != 0x155+int32(i) || !bytes.Equal(p.Data, payload) {
			t.Fatalf("frame %d: %d %v", i, p.ID, err)
		}
	}
	if wire.reads != 1 {
		t.Fatalf("reads=%d", wire.reads)
	}
	if _, err := r.ReadPacket(); err != io.EOF {
		t.Fatalf("trailing data: %v", err)
	}
}

func TestStreamSwitchPreservesNextByte(t *testing.T) {
	var wire countedStream
	w := NewWriter(&wire)
	if err := w.WritePacket(2, []byte("login")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := w.WritePacket(3, []byte("play")); err != nil {
			t.Fatal(err)
		}
	}
	r := NewReader(&wire)
	if p, err := r.ReadPacket(); err != nil || p.ID != 2 || wire.Len() == 0 {
		t.Fatalf("read past key exchange: id %d remaining %d err %v", p.ID, wire.Len(), err)
	}
	// The new reader owns everything after the login frame, as it would
	// after installing a connection's stream wrapper.
	r = NewReader(&wire)
	r.EnableReadAhead()
	before := wire.reads
	for range 2 {
		p, err := r.ReadPacket()
		if err != nil || p.ID != 3 || string(p.Data) != "play" {
			t.Fatalf("frame %v err %v", p, err)
		}
	}
	if wire.reads-before != 1 {
		t.Fatalf("read calls %d", wire.reads-before)
	}
}
