package server

import (
	"fmt"
	"math"
	"sync"
	"testing"
)

// Compare both directions with the full visibility predicate at live
// positions. Exercise delivered and undelivered columns independently.
func TestIndexedTrackingSnapshots(t *testing.T) {
	s := simulationTestServer(t)
	s.ViewDistance = 32
	s.simulationAction(func() {
		const count = 44
		var peers [count]*Session
		var bodies [count]*Entity
		for i := range peers {
			q := entityViewer(t, s, []int32{776, 775}[i%2], fmt.Sprintf("Lane%d", i))
			s.entities.Remove(q.entityID.Load())
			x, z := -64+float64(i%7-3)*16, 64+float64(i/7-3)*16
			q.setPos(x, -60, z, 0, 0, true)
			q.sent = map[[2]int]bool{}
			q.info.ViewDistance = byte([]int{1, 2, 3, 4, 5, 16, 32, 48}[i%8])
			if i%11 == 1 {
				q.dim.Store(s.dims[dimNether])
			}
			e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, Dim: q.dimName(), UUID: q.getUUID(), javaPlayer: q, X: x, Y: -60, Z: z})
			q.setEntityID(e.ID)
			peers[i], bodies[i] = q, e
		}
		if s.trackRangeBlocks(bodies[0]) < 16*32 {
			t.Fatal("player no longer spans a full view")
		}
		mover := peers[0]
		body := bodies[0]
		for step := range 120 {
			s.ViewDistance = []int{2, 4, 32, 9}[step/5%4]
			cx, cz := -64., 64.
			switch step % 10 {
			case 0:
				cx = -800
			case 1:
				cz = 800
			case 2:
				cx = math.Nextafter(-64, -65)
			case 3:
				cz = math.Nextafter(64, 63)
			case 4:
				cx += 32
			case 5:
				cx -= 32.00001
			}
			mover.info.ViewDistance = byte([]int{1, 4, 16, 32}[step/3%4])
			mover.setPos(cx, -60, cz, 0, 0, true)
			live := *body
			live.X, live.Z = cx, cz
			ix, iz := chunkCenterAt(cx, cz)
			for k := 1; k < count; k++ {
				peer, e := peers[k], bodies[k]
				x, z := e.X, e.Z
				if k%3 == 0 {
					x += float64(step%7) * .125
					z -= float64(step%3) * .25
				}
				peer.setPos(x, -60+float64(step%4), z, 0, 0, true)
				peer.sent[[2]int{ix, iz}] = (step*7+k)%5 != 2
				jx, jz := chunkCenterAt(x, z)
				mover.sent[[2]int{jx, jz}] = (step+k*3)%7 != 1
				e.Dormant = (step+k)%19 == 0
			}
			if !s.refreshIndexedPairs(mover, body) {
				t.Fatal("expected indexed path")
			}
			for k := 1; k < count; k++ {
				peer, e := peers[k], bodies[k]
				px, _, pz, _, _, _ := peer.Pos()
				if got, want := peer.tracksEntity(body.ID), s.pairable(peer, &live); got != want {
					t.Fatalf("step %d observer %d got %t want %t", step, k, got, want)
				}
				if got, want := mover.tracksEntity(e.ID), s.pairableAt(mover, e, px, pz); got != want {
					t.Fatalf("step %d subject %d got %t want %t", step, k, got, want)
				}
				entityPackets(t, peer)
			}
			entityPackets(t, mover)
		}
	})
}

func TestTrackingSnapshotConcurrent(t *testing.T) {
	var d sessionDirectory
	a, b := &Session{}, &Session{}
	a.setEntityID(1)
	b.setEntityID(2)
	d.Store(1, a)
	d.Store(2, b)
	a.setTracked(2, true)
	b.setTracked(1, true)
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 4096 {
			x := float64(i%641 - 320)
			b.setPos(x, x*2, -x, 0, 0, true)
		}
	})
	for range 1024 {
		rows, old := d.trackingNeighbors(a, 0, 0, 64, 1, nil, nil)
		if len(rows) != 1 {
			t.Fatalf("got %d copies of former observer", len(rows))
		}
		row := rows[0]
		x := row.pos[0]
		if row.q != b || row.pos[1] != 2*x || row.pos[2] != -x || row.distance2 != 2*x*x || !row.seesMover || !row.seenByMover || row.body != 2 {
			t.Fatalf("inconsistent row %+v", row)
		}
		if (len(old) > 0) != (row.distance2 > 64*64) {
			t.Fatal("inconsistent far pairing")
		}
	}
	wg.Wait()
	d.Delete(2)
	if near, old := d.trackingNeighbors(a, 0, 0, 64, 1, nil, nil); len(near) != 0 || len(old) != 1 || old[0] != 2 {
		t.Fatal("lost detached subject")
	}
}
