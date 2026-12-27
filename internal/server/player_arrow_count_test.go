package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
)

func TestPlayerArrowCountMetadata(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "Quiver")
	s.simulationAction(func() {
		player, ok := s.entities.GetPtr(p.entityID.Load())
		if !ok {
			t.Fatal("missing body")
		}
		if err := s.sendJoinPlayerMetadata(p, player); err != nil {
			t.Fatal(err)
		}
		entityPackets(t, p)
		flush := func(want ...byte) {
			t.Helper()
			s.poseFlush(p)
			packets := entityPackets(t, p)
			if len(want) == 0 {
				if len(packets) != 0 {
					t.Fatalf("unexpected %x", packets[0].data)
				}
				return
			}
			if len(packets) != 1 || packets[0].id != IDPlayEntityMetadata {
				t.Fatal("metadata", packets)
			}
			var b protocol.Buffer
			b.VarInt(player.ID)
			b.Raw(want)
			if !bytes.Equal(b.Bytes(), packets[0].data) {
				t.Fatalf("got %x want %x", packets[0].data, b.Bytes())
			}
		}
		flush()
		p.health = 18
		p.embedded.count = 1
		// The private Set Health baseline and a pairing are independent
		// of changes pending for the current trackers.
		p.healthDirty.Store(true)
		flush()
		s.flushHealth(p)
		if packets := entityPackets(t, p); len(packets) != 1 || packets[0].id != IDPlaySetHealth {
			t.Fatal("expected private health", packets)
		}
		if pair := s.playerAttachMetadata(player); !bytes.Contains(pair, []byte{9, 3, 0x41, 0x90, 0, 0, 12, 1, 1}) {
			t.Fatalf("pairing %x", pair)
		}
		flush(9, 3, 0x41, 0x90, 0, 0, 12, 1, 1, 255)
		flush()
		p.health = 16
		flush(9, 3, 0x41, 0x80, 0, 0, 255)
		p.embedded.delay = 1
		p.embedded.tick()
		flush(12, 1, 0, 255)
		flush()
		p.food--
		p.saturation = 0
		flush()
	})
}
func TestPlayerArrowCountOnRespawn(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "NewBody")
	s.simulationAction(func() {
		p.embedded = embeddedArrows{count: 3, delay: 400}
		p.trackedArrows = 3
		s.resetPlayerBodyAttributes(p)
		if p.embedded != (embeddedArrows{}) || p.trackedArrows != 0 {
			t.Fatal("stale arrows", p.embedded, p.trackedArrows)
		}
	})
}
