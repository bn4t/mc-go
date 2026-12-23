package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
)

func TestPlayerShiftTracker(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "ShiftTest", .5, 160, .5)
	e := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld, X: .5, Y: 160, Z: .5})
	sess.setEntityID(e.ID)
	sess.spawned.Store(true)
	input := func(keys byte, flags uint32) {
		t.Helper()
		s.handlePlayerInput(sess, protocol.Packet{ID: IDPlayPlayerInputSB, Data: []byte{keys}})
		if got := sess.sharedFlags.Load(); got != flags || len(sess.sendCh) != 0 {
			t.Fatalf("input %x pairing flags %x want %x, queued %d", keys, got, flags, len(sess.sendCh))
		}
	}
	flush := func(entries ...byte) {
		t.Helper()
		s.poseFlush(sess)
		if len(entries) != 0 {
			if len(sess.sendCh) != 1 {
				t.Fatalf("queued %d packets for %x", len(sess.sendCh), entries)
			}
			p := materializeOutboundPacket(t, sess, <-sess.sendCh)
			var want protocol.Buffer
			want.VarInt(e.ID)
			want.Raw(entries)
			want.Byte(255)
			if p.id != IDPlayEntityMetadata || !bytes.Equal(p.data, want.Bytes()) {
				t.Fatalf("packet %x %x want metadata %x", p.id, p.data, want.Bytes())
			}
		}
		if len(sess.sendCh) != 0 {
			t.Fatalf("unexpected packets %d", len(sess.sendCh))
		}
		s.updatePlayerPose(sess)
	}
	s.simulationAction(func() {
		sess.sprinting = true
		input(0x20, 10)
		input(0, 8)
		flush(0, 0, 8)
		flush()
		input(0x20, 10)
		flush(0, 0, 10)
		flush(6, 20, 5)
		input(0xff, 10)
		flush()
		input(0xdf, 8)
		flush(0, 0, 8)
		flush(6, 20, 0)
		input(0x20, 10)
		flush(0, 0, 10)
		input(0, 8)
		flush(0, 0, 8, 6, 20, 5)
		flush(6, 20, 0)
		flush()
	})
}
