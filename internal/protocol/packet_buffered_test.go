package protocol

import (
	"bytes"
	"io"
	"testing"
)

func TestBufferedEmpty(t *testing.T) {
	for _, threshold := range []int32{-1, 0, 1, 2, 256} {
		var wire countedStream
		w := NewWriter(&wire)
		w.SetThreshold(threshold)
		for _, p := range []Packet{{ID: 1}, {ID: 13}, {ID: 13, Data: []byte{17}}, {ID: 127}, {ID: 128}} {
			if err := w.WritePacket(p.ID, p.Data); err != nil {
				t.Fatal(err)
			}
		}
		r := NewReader(&wire)
		r.SetServerboundThreshold(threshold)
		if r.TakeBufferedEmpty(1) {
			t.Fatal("no read-ahead")
		}
		r.EnableReadAhead()
		if r.TakeBufferedEmpty(1) || wire.reads != 0 {
			t.Fatal("triggered a read")
		}
		check := func(id int32, data []byte) {
			t.Helper()
			p, err := r.ReadPacket()
			if err != nil || p.ID != id || !bytes.Equal(p.Data, data) {
				t.Fatalf("threshold %d next %#v %v", threshold, p, err)
			}
		}
		check(1, nil)
		for _, id := range []int32{-1, 12, 14, 269} {
			if r.TakeBufferedEmpty(id) {
				t.Fatal("consumed wrong ID", id)
			}
		}
		empty := func(id int32) {
			t.Helper()
			n := wire.reads
			consumed := r.TakeBufferedEmpty(id)
			if n != wire.reads || consumed != (threshold < 0 || threshold > 1) {
				t.Fatalf("threshold=%d, id=%d, took=%v reads=%d", threshold, id, consumed, wire.reads-n)
			}
			if !consumed {
				check(id, nil)
			}
		}
		empty(13)
		if r.TakeBufferedEmpty(13) {
			t.Fatal("consumed packet with data")
		}
		check(13, []byte{17})
		empty(127)
		if r.TakeBufferedEmpty(128) || r.TakeBufferedEmpty(0) {
			t.Fatal("misread wide ID")
		}
		check(128, nil)
		if r.TakeBufferedEmpty(13) || wire.reads != 1 {
			t.Fatal("read past stream")
		}
		if _, err := r.ReadPacket(); err != io.EOF {
			t.Fatal(err)
		}
	}
}

func TestBufferedEmptyFragment(t *testing.T) {
	data := []byte{1, 7, 1, 13, 2, 141, 0, 129, 0, 13, 1, 13}
	stream := &oneFrameTimeout{wire: data, split: 3}
	r := NewReader(stream)
	r.EnableReadAhead()
	if p, e := r.ReadPacket(); e != nil || p.ID != 7 {
		t.Fatal(p, e)
	}
	if r.TakeBufferedEmpty(13) || stream.injected {
		t.Fatal("lookahead read partial packet")
	}
	if _, e := r.ReadPacket(); e == nil || !stream.injected {
		t.Fatal("lost deadline", e)
	}
	if r.TakeBufferedEmpty(13) {
		t.Fatal("inside interrupted packet")
	}
	for range 3 {
		if r.TakeBufferedEmpty(13) {
			t.Fatal("consumed partial or noncanonical frame")
		}
		if p, e := r.ReadPacket(); e != nil || p.ID != 13 || len(p.Data) != 0 {
			t.Fatal(p, e)
		}
	}
	if !r.TakeBufferedEmpty(13) {
		t.Fatal("lost final packet")
	}
}
