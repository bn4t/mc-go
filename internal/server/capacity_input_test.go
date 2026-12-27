package server

import (
	"bytes"
	"errors"
	"io"
	"sync"
	"testing"

	"mc-go/internal/protocol"
)

type inputWrites struct {
	bytes.Buffer
	calls int
	fail  bool
}

func (w *inputWrites) Write(p []byte) (int, error) {
	w.calls++
	if w.fail {
		return 0, io.ErrClosedPipe
	}
	return w.Buffer.Write(p)
}

func TestCapacityClientInput(t *testing.T) {
	for _, threshold := range []int32{-1, 0, 256} {
		var separate []byte
		for _, batch := range []bool{false, true} {
			out := &inputWrites{}
			c := &capacityClient{writer: protocol.NewWriter(out), x: -16, z: 14, batch: batch}
			c.writer.SetThreshold(threshold)
			for _, k := range []int{0, 1, 20, 40} {
				if err := c.playInput(0, k); err != nil {
					t.Fatal(err)
				}
				if k == 20 {
					if c.skipped != 1 || c.seq != 1 || c.action.IsZero() {
						t.Fatal("did not wait for receipt")
					}
					var b protocol.Buffer
					b.VarInt(1)
					if err := c.watchAction(protocol.Packet{ID: IDPlayBlockChangedAck, Data: b.Bytes()}); err != nil || c.action.IsZero() {
						t.Fatal("ack alone finished action", err)
					}
					var block protocol.Buffer
					block.Position(-14, -60, 14)
					block.VarInt(StateStone)
					if err := c.watchAction(protocol.Packet{ID: IDPlayBlockUpdateCB, Data: block.Bytes()}); err != nil || !c.action.IsZero() {
						t.Fatal("prediction did not complete", err)
					}
				}
			}
			if c.sent.Load() != 4 || c.seq != 2 || c.action.IsZero() || len(c.latency) != 1 || c.skipped != 1 {
				t.Fatal("bad input counters")
			}
			if batch {
				if out.calls != 4 || !bytes.Equal(out.Bytes(), separate) {
					t.Fatalf("batch changed frames or used %d writes", out.calls)
				}
			} else {
				if out.calls < 10 {
					t.Fatal("control sends not separate")
				}
				separate = bytes.Clone(out.Bytes())
			}
			reader := protocol.NewReader(out)
			reader.SetThreshold(threshold)
			move, end := int32(IDPlayMovePosRotSB), int32(IDPlayClientTickEndSB)
			for i, id := range []int32{move, IDPlayUseItemOnSB, end, move, end, move, end, move, IDPlayPlayerActionSB, end} {
				p, err := reader.ReadPacket()
				if err != nil || p.ID != id {
					t.Fatalf("turn packet %d got %d want %d err %v", i, p.ID, id, err)
				}
				if id == end && len(p.Data) != 0 || id == move && len(p.Data) != 33 {
					t.Fatal("bad frame length")
				}
			}
			if _, err := reader.ReadPacket(); !errors.Is(err, io.EOF) {
				t.Fatal("expected EOF", err)
			}
		}
	}
}

func TestCapacityClientInputClosed(t *testing.T) {
	for _, batch := range []bool{false, true} {
		out := &inputWrites{fail: true}
		c := &capacityClient{writer: protocol.NewWriter(out), batch: batch}
		if err := c.playInput(0, 0); !errors.Is(err, io.ErrClosedPipe) || c.sent.Load() != 0 {
			t.Fatal("failed send counted", err)
		}
		out.fail = false
		if err := c.send(IDPlayKeepAliveSB, make([]byte, 8)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCapacityClientControlReplies(t *testing.T) {
	out := &inputWrites{}
	c := &capacityClient{writer: protocol.NewWriter(out), batch: true}
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 64 {
			if err := c.send(IDPlayKeepAliveSB, make([]byte, 8)); err != nil {
				t.Error(err)
				return
			}
		}
	})
	for i := range 64 {
		if err := c.playInput(0, i); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	r := protocol.NewReader(out)
	var frames, replies, blocks int
	for {
		packet, err := r.ReadPacket()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if packet.ID == IDPlayKeepAliveSB {
			replies++
			continue
		}
		if packet.ID != IDPlayMovePosRotSB {
			t.Fatal("expected movement")
		}
		p, err := r.ReadPacket()
		if err == nil && p.ID == IDPlayUseItemOnSB {
			blocks++
			p, err = r.ReadPacket()
		}
		if err != nil || p.ID != IDPlayClientTickEndSB {
			t.Fatal("turn interrupted", err)
		}
		frames++
	}
	if frames != 64 || replies != 64 || blocks != 1 || c.skipped != 3 {
		t.Fatal(frames, replies, blocks, c.skipped)
	}
}
