package server

import (
	"fmt"
	"slices"
	"sync"
	"testing"
)

func TestSessionDirectoryTransitions(t *testing.T) {
	var d sessionDirectory
	q := &Session{}
	q.setPos(-.01, 64, 64, 0, 0, true)
	q.setTracked(7, true)
	check := func(x, z float64, body int32, want ...*Session) {
		t.Helper()
		if got := d.nearby(x, z, 0, body, nil); !slices.Equal(got, want) {
			t.Fatalf("near %v %v (body %d) got %d want %d", x, z, body, len(got), len(want))
		}
	}
	d.Store(1, q)
	check(-1, 65, 7, q)
	check(0, 64, 0)
	check(0, 64, 7, q)
	q.setPos(127.99, 64, -64, 0, 0, true)
	check(-1, 65, 0)
	check(64, -64, 0, q)
	q.clearTracked()
	check(-1, 65, 7)
	q.setTracked(9, true)
	next := &Session{}
	d.Store(1, next)
	check(0, 0, 0, next)
	check(64, -64, 9)
	q.setTracked(9, true)
	if len(d.viewersOf(9, nil)) != 0 {
		t.Fatal("detached viewer reappeared")
	}
	d.Delete(1)
	if len(d.cells) != 0 || len(d.viewers) != 0 {
		t.Fatal("directory retained empty buckets")
	}
}

func TestSessionDirectoryConcurrentUpdates(t *testing.T) {
	var d sessionDirectory
	q := &Session{}
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 256 {
			q.setPos(float64(i)*80, 0, 0, 0, 0, true)
		}
	})
	wg.Go(func() {
		for i := range 256 {
			q.setTracked(1, i%2 == 0)
			d.viewersOf(1, nil)
		}
	})
	wg.Go(func() {
		for range 256 {
			d.Store(1, q)
			d.nearby(0, 0, 64, 1, nil)
			d.Delete(1)
		}
	})
	wg.Wait()
	d.Store(1, q)
	q.setTracked(1, true)
	if got := d.nearby(255*80, 0, 0, 1, nil); len(got) != 1 || got[0] != q {
		t.Fatal("lost or duplicate session")
	}
	d.Delete(1)
	if len(d.viewers)+len(d.cells) != 0 {
		t.Fatal("leaked session")
	}
}

func TestIndexedMovementTracking(t *testing.T) {
	s := simulationTestServer(t)
	s.ViewDistance = 4
	s.simulationAction(func() {
		viewers := make([]*Session, 12)
		for i := range viewers {
			q := entityViewer(t, s, 776, fmt.Sprintf("Grid%d", i))
			s.entities.Remove(q.entityID.Load())
			x := float64((i - 6) * 32)
			q.setPos(x, -60, 0, 0, 0, true)
			q.info.ViewDistance = byte(2 + i%3)
			q.sent = make(map[[2]int]bool)
			for cx := -48; cx <= 48; cx++ {
				q.sent[[2]int{cx, 0}] = true
			}
			e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, Dim: dimOverworld, UUID: q.getUUID(), javaPlayer: q, X: x, Y: -60})
			q.setEntityID(e.ID)
			viewers[i] = q
		}
		pig := s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Dim: dimOverworld, X: 8, Y: -60})
		for _, q := range viewers {
			s.retrackSession(q)
			entityPackets(t, q)
		}
		mover := viewers[6]
		body, _ := s.entities.GetPtr(mover.entityID.Load())
		// Leave the stored body untouched throughout. Both entering and
		// departing viewers must observe the live pose.
		for step, x := range []float64{-640, -128, -96, -64.01, -64, -63.99, -.01, 0, .01, 31.99, 32, 32.01, 63.99, 64, 64.01, 160, 640, 0} {
			mover.setPos(x, -60, 0, 0, 0, true)
			if !s.refreshIndexedPairs(mover, body) {
				t.Fatal("expected indexed path")
			}
			observers := s.sessions.viewersOf(body.ID, nil)
			for _, q := range viewers {
				other, _ := s.entities.GetPtr(q.entityID.Load())
				live := *body
				live.X = x
				want := s.pairable(q, &live)
				if q.tracksEntity(body.ID) != want || slices.Contains(observers, q) != want {
					t.Fatalf("step %d x %v viewer %d visible=%t want %t", step, x, q.id, q.tracksEntity(body.ID), want)
				}
				if got, want := mover.tracksEntity(other.ID), s.pairable(mover, other); got != want {
					t.Fatalf("step %d x %v subject %d visible=%t want %t", step, x, q.id, got, want)
				}
				entityPackets(t, q)
			}
			if mover.tracksEntity(pig.ID) != s.pairable(mover, pig) {
				t.Fatalf("step %d lost pig tracking", step)
			}
			if body.X != 0 {
				t.Fatalf("live check moved stored body to %v", body.X)
			}
		}
		// A deferred teleport may not promote a newly delivered column.
		q := viewers[7]
		mover.setTracked(q.entityID.Load(), false)
		mover.beforeTeleportColumns = map[[2]int]bool{}
		s.refreshPlayerPairs(mover, body)
		if mover.tracksEntity(q.entityID.Load()) {
			t.Fatal("prematurely paired after teleport")
		}
		s.refreshMovementTracking(mover)
		if !mover.tracksEntity(q.entityID.Load()) {
			t.Fatal("movement did not release pairing")
		}
	})
}
