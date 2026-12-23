package protocol

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"testing"
)

type batchSink struct {
	bytes.Buffer
	writes []int
}

func (s *batchSink) Write(p []byte) (int, error) {
	s.writes = append(s.writes, len(p))
	return s.Buffer.Write(p)
}

func TestWriterBatchMatchesIndividualFrames(t *testing.T) {
	for _, threshold := range []int32{-1, 0, 256} {
		t.Run(fmt.Sprint(threshold), func(t *testing.T) {
			packets := []Packet{
				{ID: 12},
				{ID: 128, Data: bytes.Repeat([]byte{17}, 253)},
				{ID: 128, Data: bytes.Repeat([]byte{32}, 254)},
				{ID: 11, Data: []byte{2}},
			}
			var want bytes.Buffer
			solo := NewWriter(&want)
			var sink batchSink
			group := NewWriter(&sink)
			if err := group.WriteBatch(nil); err != nil || group.batch != nil {
				t.Fatalf("empty batch allocated or wrote a frame: %v", err)
			}
			for _, limit := range []int32{threshold, -1} {
				solo.SetThreshold(limit)
				group.SetThreshold(limit)
				for _, p := range packets {
					if err := solo.WritePacket(p.ID, p.Data); err != nil {
						t.Fatal(err)
					}
				}
				if err := group.WriteBatch(packets); err != nil {
					t.Fatal(err)
				}
			}
			if len(sink.writes) != 2 || !bytes.Equal(sink.Bytes(), want.Bytes()) {
				t.Fatalf("writes %v, same stream %t", sink.writes, bytes.Equal(sink.Bytes(), want.Bytes()))
			}
		})
	}
}

func TestWriterBatchBoundaries(t *testing.T) {
	// One frame fills the scratch buffer exactly. An oversized body
	// between small frames must bypass it without reordering either.
	packets := []Packet{
		{ID: 1, Data: make([]byte, batchBufferSize-4)},
		{ID: 2},
		{ID: 3, Data: make([]byte, batchBufferSize+1)},
		{ID: 4},
	}
	var sink batchSink
	w := NewWriter(&sink)
	if err := w.WriteBatch(packets); err != nil {
		t.Fatal(err)
	}
	want := []int{batchBufferSize, 2, 4, batchBufferSize + 1, 2}
	if cap(w.batch) != batchBufferSize || !slices.Equal(sink.writes, want) {
		t.Fatalf("capacity %d, writes %v, want %v", cap(w.batch), sink.writes, want)
	}
	r := NewReader(&sink)
	for _, p := range packets {
		got, err := r.ReadPacket()
		if err != nil || p.ID != got.ID || !bytes.Equal(p.Data, got.Data) {
			t.Fatalf("frame %d decoded as %d, length %d, error %v", p.ID, got.ID, len(got.Data), err)
		}
	}
	for at := 1; at <= len(want); at++ {
		short := &shortPacketWriter{shortAt: at}
		if err := NewWriter(short).WriteBatch(packets); !errors.Is(err, io.ErrShortWrite) || short.calls != at {
			t.Fatalf("short part %d: %d writes, error %v", at, short.calls, err)
		}
	}
	if err := w.WriteBatch([]Packet{{ID: 1, Data: make([]byte, MaxPacketLen)}}); !errors.Is(err, ErrPacketTooLarge) {
		t.Fatalf("oversized frame error %v", err)
	}
}
