package server

import (
	"bytes"
	"fmt"
	"testing"
)

func TestForgetTrackedColumns(t *testing.T) {
	s := simulationTestServer(t)
	s.simulationAction(func() {
		viewer := entityViewer(t, s, 776, "Unloading")
		p := entityViewer(t, s, 776, "Crossed")
		s.entities.Remove(p.entityID.Load())
		e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, UUID: p.getUUID(), javaPlayer: p, Dim: dimOverworld, X: 20, Y: -60})
		p.setEntityID(e.ID)
		p.setPos(-.01, -60, 16, 0, 0, true)
		pig := s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Dim: dimOverworld, X: 16, Y: -60})
		stay := s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Dim: dimOverworld, X: 16, Y: -60, Z: 16})
		other := s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Dim: dimNether, X: 16, Y: -60})
		for _, body := range []*Entity{pig, e, stay, other} {
			viewer.setTracked(body.ID, true)
		}
		entityPackets(t, viewer)
		s.unpairColumns(viewer, [][2]int{{-1, 1}, {1, 0}})
		packets := entityPackets(t, viewer)
		if len(packets) != 2 {
			t.Fatalf("got %d removals", len(packets))
		}
		for i, id := range []int32{e.ID, pig.ID} {
			if packets[i].id != viewer.ids().PlayRemoveEntity || !bytes.Equal(packets[i].data, encodeRemove(id)) || viewer.tracksEntity(id) || len(s.sessions.viewersOf(id, nil)) != 0 {
				t.Fatalf("wrong removal %d for %d", i, id)
			}
		}
		if !viewer.tracksEntity(stay.ID) || !viewer.tracksEntity(other.ID) {
			t.Fatal("dropped a retained column or dimension")
		}
	})
}

func TestLargeSectionTransitions(t *testing.T) {
	s := simulationTestServer(t)
	s.ViewDistance = 4
	s.simulationAction(func() {
		// Exercise the indexed pass as well as the unchanged-section skip.
		var near, far *Session
		for i := 0; i < 66; i++ {
			q := entityViewer(t, s, 776, fmt.Sprintf("Section%d", i))
			q.info.ViewDistance = 4
			q.sent = map[[2]int]bool{{0, 0}: true, {-32, 0}: true}
			x := float64(i * 256)
			if i == 0 {
				near = q
			}
			if i == 1 {
				far = q
				x = -512
			}
			q.setPos(x, -60, 0, 0, 0, true)
		}
		mover := entityViewer(t, s, 776, "Changing")
		s.entities.Remove(mover.entityID.Load())
		body := s.entities.Spawn(&Entity{Type: EntityTypePlayer, UUID: mover.getUUID(), javaPlayer: mover, Dim: dimOverworld, X: 120, Y: -60})
		mover.setEntityID(body.ID)
		for _, x := range []float64{.5, .75, -511.5, -511.51, .25} {
			mover.setPos(x, -60, .5, 0, 0, true)
			s.entityTrackStep()
			if near.tracksEntity(body.ID) != (x > 0) || far.tracksEntity(body.ID) != (x < 0) || body.X != 120 {
				t.Fatalf("visibility at %v near=%t far=%t stored=%v", x, near.tracksEntity(body.ID), far.tracksEntity(body.ID), body.X)
			}
		}
	})
}
