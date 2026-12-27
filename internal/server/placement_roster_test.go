package server

import (
	"fmt"
	"math"
	"testing"

	"mc-go/internal/world"
)

func TestPlacementLivePlayerBounds(t *testing.T) {
	s := simulationTestServer(t)
	q := placeSession(t, s, "Bounds", -1, -60, .5)
	q.spawned.Store(true)
	q.setMode(GameModeSurvival)
	d := q.dimension()
	e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, Dim: d.name, javaPlayer: q, X: 50, Y: -60, Z: 50})
	q.setEntityID(e.ID)
	check := func(want bool) {
		t.Helper()
		if got := s.placeUnobstructed(d, world.Stone, world.Pos{Y: -60}); got != want {
			t.Fatalf("pose=%d scale=%g position=%v got clear=%t want %t", e.Pose, q.collisionScale, q.position(), got, want)
		}
	}
	for _, pose := range []int32{0, 1, 2, 3, 4, 5, 7, 12} {
		for _, scale := range []float32{.0625, .5, 1, 1.5, 16} {
			e.Pose, q.collisionScale = pose, scale
			w, h := playerPoseDimsAtScale(pose, scale)
			q.setPos(-w, -60, .5, 0, 0, true)
			check(true)
			q.setPos(math.Nextafter(-w, 0), -60, .5, 0, 0, true)
			check(false)
			q.setPos(.5, -60-h, .5, 0, 0, true)
			check(true)
			q.setPos(.5, -60-h+.001, .5, 0, 0, true)
			check(false)
		}
	}
	q.spawned.Store(false)
	check(true)
	q.spawned.Store(true)
	q.setMode(GameModeSpectator)
	check(true)
	q.setMode(GameModeCreative)
	check(false)
	q.active.Store(false)
	check(true)
	q.active.Store(true)
	q.dim.Store(s.dims[dimNether])
	check(true)
	q.dimSwapPrev.Store(d)
	q.dimSwapDepth.Store(1)
	check(false)
	q.dimSwapDepth.Store(0)
	q.dimSwapPrev.Store(nil)
	q.dim.Store(d)
}

func TestPlacementBodyMembership(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimOverworld]
	for _, r := range []struct {
		name                 string
		marker, dying, clear bool
	}{
		{"cow", false, true, false}, {"cow", false, false, false},
		{"armor_stand", true, false, true}, {"armor_stand", false, false, false},
		{"oak_boat", false, false, false}, {"minecart", false, false, false},
		{"falling_block", false, false, false}, {"tnt", false, false, false},
		{"item", false, false, true}, {"arrow", false, false, true},
		{"player", false, false, true},
	} {
		p := world.Pos{X: -65, Y: -60, Z: 63}
		e := s.entities.Spawn(&Entity{Type: mustEntityType(r.name), Dim: d.name, X: -64.5, Y: -60, Z: 63.5, Dying: r.dying, ArmorStandMarker: r.marker})
		if got := s.placeUnobstructed(d, world.Stone, p); got != r.clear {
			t.Fatalf("%+v got clear=%t", r, got)
		}
		e.Dim = dimNether
		if !s.placeUnobstructed(d, world.Stone, p) {
			t.Fatalf("other dimension: %s", r.name)
		}
		e.Dim = d.name
		s.entities.Remove(e.ID)
		if !s.placeUnobstructed(d, world.Stone, p) {
			t.Fatalf("removed: %s", r.name)
		}
	}
}

// Keep the admission and body setup out of the placement measurement.
func BenchmarkPlacementCrowdedWorld(b *testing.B) {
	s := New("unused")
	s.MaxPlayers = 1000
	b.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	d := s.dims[dimOverworld]
	for i := range 1000 {
		q := &Session{id: s.nextID.Add(1), server: s, ver: LatestVersion()}
		q.java, q.core = q, s
		q.setIdentity(fmt.Sprintf("Build%d", i), [16]byte{byte(i), byte(i >> 8), 1})
		q.setPos(float64(i*4), -60, .5, 0, 0, true)
		q.dim.Store(d)
		q.state.Store(StatePlay)
		q.spawned.Store(true)
		if err := s.reservePlayerOwned(b.Context(), &q.playerRecord); err != nil {
			b.Fatal(err)
		}
		s.commitPlayerAdmissionOwned(&q.playerRecord)
		e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, Dim: d.name, javaPlayer: q, X: float64(i * 4), Y: -60, Z: .5})
		q.setEntityID(e.ID)
	}
	b.ReportAllocs()
	for b.Loop() {
		if !s.placeUnobstructed(d, world.Stone, world.Pos{X: 2, Y: -60}) {
			b.Fatal("unexpected obstruction")
		}
	}
}
