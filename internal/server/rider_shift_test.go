package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
)

func TestRiderShiftSeatUpdate(t *testing.T) {
	for _, tc := range []string{"next frame", "new list", "removed vehicle"} {
		t.Run(tc, func(t *testing.T) {
			s := simulationTestServer(t)
			t.Cleanup(s.Stop)
			rider := entityViewer(t, s, 776, "Rider")
			rear := entityViewer(t, s, 776, "Rear")
			viewer := entityViewer(t, s, 776, "Viewer")
			boat := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld, X: .5, Y: -60, Z: .5, Passengers: []int32{rider.entityID.Load(), rear.entityID.Load()}})
			rider.riding.Store(boat.ID)
			rear.riding.Store(boat.ID)
			for _, m := range []*Session{rider, rear, viewer} {
				m.setTracked(boat.ID, true)
			}
			check := func(m *Session, expected ...[]int32) {
				t.Helper()
				n := 0
				for _, p := range entityPackets(t, m) {
					if p.id != m.ids().PlaySetPassengers {
						continue
					}
					if n >= len(expected) {
						t.Fatalf("%s unexpected seats %x", m.getName(), p.data)
					}
					var b protocol.Buffer
					b.VarInt(boat.ID)
					b.VarInt(int32(len(expected[n])))
					for _, id := range expected[n] {
						b.VarInt(id)
					}
					if !bytes.Equal(p.data, b.Bytes()) {
						t.Fatalf("%s got %x want %x", m.getName(), p.data, b.Bytes())
					}
					n++
				}
				if n != len(expected) {
					t.Fatalf("%s saw %d seat updates, want %d", m.getName(), n, len(expected))
				}
			}
			s.simulationAction(func() {
				s.handlePlayerInput(rider, protocol.Packet{ID: IDPlayPlayerInputSB, Data: []byte{0x20}})
				if rider.riding.Load() != boat.ID {
					t.Fatal("input released the seat before the player frame")
				}
				s.dismountOnInput(rider, rider.effectNow())
				if rider.riding.Load() != 0 || rear.riding.Load() != boat.ID {
					t.Fatal("wrong passenger detached")
				}
				remaining := []int32{rear.entityID.Load()}
				check(rider, remaining)
				check(rear)
				check(viewer)
				switch tc {
				case "next frame":
					s.flushSeatChanges()
					check(rider)
					check(rear, remaining)
					check(viewer, remaining)
				case "new list":
					s.detachPlayerVehicle(rear)
					for _, m := range []*Session{rider, rear, viewer} {
						check(m, nil)
					}
				case "removed vehicle":
					s.entities.Remove(boat.ID)
				}
				s.flushSeatChanges()
				for _, m := range []*Session{rider, rear, viewer} {
					check(m)
				}
				if len(s.pendingSeatChanges) != 0 {
					t.Fatal("stale passenger notification")
				}
			})
		})
	}
}
