package server

import (
	"math"
	"math/rand/v2"
	"testing"

	"mc-go/internal/world"
)

func TestPlayerAirSweepEffects(t *testing.T) {
	s := newPoseScanServer(t)
	q := newPoseScanPlayer(s, -.5, -16.5)
	q.state.Store(StatePlay)
	q.spawned.Store(true)
	e, _ := s.entities.GetPtr(q.entityID.Load())
	w := q.world()
	const y = poseScanFixtureY
	at := [3]float64{-.5, y, -16.5}
	a, b := at, at
	a[0]--
	b[0]++
	cell := world.Pos{X: -1, Y: y, Z: -17}
	q.terrain.prepare(w, at[0], at[1], at[2])
	if !q.terrain.airSweep(w, a, b, .3, 1.8) {
		t.Fatal("clear sweep missed")
	}
	for _, before := range []int32{0, -6, 91} {
		e.IsInPowderSnow = true
		q.fireTicks = before
		s.playerInsideBlocksAlong(q, a, b)
		if e.IsInPowderSnow || q.fireTicks != settledPlayerFire(before, before) {
			t.Fatalf("leaving powder fire=%d inside=%v", q.fireTicks, e.IsInPowderSnow)
		}
	}
	w.SetBlock(cell, world.BlockStateMust("nether_portal"))
	if q.terrain.airSweep(w, a, b, .3, 1.8) {
		t.Fatal("stale sweep")
	}
	if got, hit := s.playerNetherPortalContact(q, a, b); !hit || got != cell {
		t.Fatalf("new portal %v %v", got, hit)
	}
	for _, name := range []string{"nether_portal", "cobweb", "fire", "soul_fire", "sweet_berry_bush", "water_cauldron", "powder_snow", "lava", "stone"} {
		w.SetBlock(cell, world.BlockStateMust(name))
		q.terrain.prepare(w, at[0], at[1], at[2])
		if q.terrain.airSweep(w, a, b, .3, 1.8) || q.terrain.airSweep(w, b, a, .3, 1.8) {
			t.Fatal("missed crossing", name)
		}
		if name == "cobweb" && !s.playerStuckBlocks(q, a, b).web {
			t.Fatal("missed web")
		}
		if name == "fire" && !q.terrain.airSweep(w, b, b, .3, 1.8) {
			t.Fatal("distant fire blocked separate column")
		}
	}
	w.SetBlock(cell, world.Air)
	q.terrain.prepare(w, at[0], at[1], at[2])
	for _, edge := range [][3]float64{{-3, y, -16}, {1.75, y, -16}, {0, y, -14.25}, {0, y, -19}, {0, math.Nextafter(y, 0), -16}, {0, y + 2.25, -16}, {math.NaN(), y, -16}} {
		if q.terrain.airSweep(w, at, edge, .25, 1.75) || q.terrain.airSweep(w, edge, at, .25, 1.75) {
			t.Fatal("unread boundary", edge)
		}
	}
}

func TestPlayerAirSweepAgainstCells(t *testing.T) {
	s := newPoseScanServer(t)
	q := newPoseScanPlayer(s, -.5, 31.5)
	w := q.world()
	r := rand.New(rand.NewPCG(776, 773))
	const y = poseScanFixtureY
	open, blocked := 0, 0
	for range 64 {
		cell := world.Pos{X: -3 + r.IntN(5), Y: y + r.IntN(4), Z: 29 + r.IntN(5)}
		w.SetBlock(cell, world.BlockStateMust("cobweb"))
		q.terrain.prepare(w, -.5, y, 31.5)
		for range 128 {
			half := .05 + r.Float64()*.45
			height := .3 + r.Float64()*2.1
			point := func() [3]float64 { return [3]float64{-2.5 + r.Float64()*4, y + r.Float64(), 29.5 + r.Float64()*4} }
			a, b := point(), point()
			minX, maxX := int(math.Floor(min(a[0], b[0])-half)), int(math.Floor(max(a[0], b[0])+half))
			minZ, maxZ := int(math.Floor(min(a[2], b[2])-half)), int(math.Floor(max(a[2], b[2])+half))
			want := true
			for x := minX; x <= maxX; x++ {
				for z := minZ; z <= maxZ; z++ {
					for dy := range 4 {
						if w.GetBlock(world.Pos{X: x, Y: y + dy, Z: z}) != world.Air {
							want = false
						}
					}
				}
			}
			if got := q.terrain.airSweep(w, a, b, half, height); got != want {
				t.Fatalf("from %v to %v half=%f height=%f cell=%v got=%v", a, b, half, height, cell, got)
			}
			if want {
				open++
			} else {
				blocked++
			}
		}
		w.SetBlock(cell, world.Air)
	}
	if open == 0 || blocked == 0 {
		t.Fatal(open, blocked)
	}
	t.Logf("checked %d open envelopes and %d blocked", open, blocked)
}

func BenchmarkPlayerAirSweep(b *testing.B) {
	s := newPoseScanServer(b)
	q := newPoseScanPlayer(s, 7.5, 8.5)
	q.state.Store(StatePlay)
	q.spawned.Store(true)
	from := [3]float64{7.5, poseScanFixtureY, 8.5}
	to := [3]float64{7.75, poseScanFixtureY, 8.75}
	for _, mode := range []string{"live", "prepared"} {
		b.Run(mode, func(b *testing.B) {
			q.terrain = playerTerrain{}
			if mode == "prepared" {
				q.terrain.prepare(q.world(), from[0], from[1], from[2])
			}
			b.ReportAllocs()
			for b.Loop() {
				s.playerInsideBlocksAlong(q, from, to)
				if s.playerStuckBlocks(q, from, to).web {
					b.Fatal("web")
				}
				if _, hit := s.playerNetherPortalContact(q, from, to); hit {
					b.Fatal("portal")
				}
			}
		})
	}
}
