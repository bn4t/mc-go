package server

import (
	"math"
	"math/rand/v2"
	"testing"

	"mc-go/internal/world"
)

func TestPlayerTerrainMutations(t *testing.T) {
	s := newPoseScanServer(t)
	q := newPoseScanPlayer(s, -.5, 16.5)
	w := q.world()
	const y = poseScanFixtureY
	box := movementContactBox(-.5, y, 16.5, .3, 1.8)
	p := world.Pos{X: -1, Y: y + 1, Z: 16}
	ready := func(want bool) {
		t.Helper()
		q.terrain.prepare(w, -.5, y, 16.5)
		if got := s.playerCanFit(q, 0); got != want {
			t.Fatalf("standing=%t, want %t", got, want)
		}
	}
	ready(true)
	if !q.terrain.clear(w, box) {
		t.Fatal("empty volume not admitted")
	}
	w.SetBlock(p, world.Stone)
	if q.terrain.clear(w, box) || s.playerCanFit(q, 0) {
		t.Fatal("missed ceiling after preparation")
	}
	ready(false)
	if !s.playerCanFit(q, 3) {
		t.Fatal("small pose under ceiling")
	}
	w.Restore(nil)
	ready(true)
	// Only block collision was ruled out. A new hard entity still counts.
	boat := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld, X: -.5, Y: y, Z: 16.5})
	if !q.terrain.clear(w, box) || s.playerCanFit(q, 0) {
		t.Fatal("ignored a live entity")
	}
	s.entities.Remove(boat.ID)
	ready(true)
	for _, b := range []string{"scaffolding", "powder_snow", "moving_piston", "shulker_box", "red_shulker_box"} {
		w.SetBlock(p, mkBlockState(t, b, nil))
		q.terrain.prepare(w, -.5, y, 16.5)
		if q.terrain.count >= 0 || q.terrain.clear(w, box) {
			t.Fatalf("static path for %s", b)
		}
	}
	w.Restore(nil)
	ready(true)
	for x := -3; x <= 1; x++ {
		for z := 14; z <= 18; z++ {
			w.SetBlock(world.Pos{X: x, Y: y + 1, Z: z}, world.Stone)
		}
	}
	ready(false)
	if q.terrain.count >= 0 {
		t.Fatal("dense volume should use live checks")
	}
}

func TestPlayerTerrainBoundary(t *testing.T) {
	w := world.New(nil, 4)
	defer w.Stop()
	var c playerTerrain
	c.prepare(w, 0.5, 100, .25)
	normal := aabb{-1, 100, -1, 1.9, 102.9, 1.9}
	if !c.clear(w, normal) {
		t.Fatal("missing interior")
	}
	for axis := range 6 {
		box := normal
		if axis < 3 {
			box[axis] = math.Nextafter(box[axis], math.Inf(-1))
		} else {
			box[axis] = math.Ceil(box[axis])
		}
		if c.clear(w, box) {
			t.Fatalf("escaped face %d", axis)
		}
	}
	for _, x := range []float64{math.NaN(), math.Inf(-1), math.MaxFloat64} {
		c.prepare(w, x, 100, 0)
		if c.clear(w, normal) {
			t.Fatal("invalid position")
		}
	}
	c.prepare(w, .5, 100, .25)
	other := world.New(nil, 4)
	defer other.Stop()
	other.SetBlock(world.Pos{X: 0, Y: 101, Z: 0}, world.Stone)
	if c.clear(other, normal) {
		t.Fatal("wrong dimension")
	}
}

func TestPlayerTerrainCold(t *testing.T) {
	provider := &scheduledPolicyProvider{}
	w := world.NewProvided(nil, 4, provider)
	defer w.Stop()
	var c playerTerrain
	box := aabb{-.3, 100, -.3, .3, 101.8, .3}
	c.prepare(w, 0, 100, 0)
	if provider.calls.Load() != 0 || c.clear(w, box) {
		t.Fatal("speculated into a cold chunk")
	}
	for _, ck := range [][2]int{{-1, -1}, {0, 0}, {0, -1}, {-1, 0}} {
		w.BaseChunk(ck[0], ck[1])
	}
	c.prepare(w, 0, 100, 0)
	if provider.calls.Load() != 4 || !c.clear(w, box) {
		t.Fatal("failed to use resident base chunks")
	}
}

func TestPlayerTerrainParallel(t *testing.T) {
	s := newPoseScanServer(t)
	players := make([]*Session, 129)
	for i := range players {
		q := newPoseScanPlayer(s, float64(i%13*8)-48.5, float64(i/13*16)-64.5)
		players[i] = q
		q.state.Store(StatePlay)
		q.active.Store(true)
		q.spawned.Store(true)
	}
	w := players[0].world()
	for step := range 10 {
		for i, q := range players {
			x, _, z, _, _, _ := q.Pos()
			b := world.Air
			if (i+step)%4 == 0 {
				b = world.Stone
			}
			w.SetBlock(world.Pos{X: int(math.Floor(x)), Y: poseScanFixtureY + 1, Z: int(math.Floor(z))}, b)
		}
		for _, workers := range []int{1, 2, 4} {
			s.SimulationWorkers = workers
			for _, q := range players {
				q.terrain = playerTerrain{}
			}
			s.preparePlayerTerrain(players)
			for i, q := range players {
				x, y, z, _, _, _ := q.Pos()
				allowed := (i+step)%4 != 0
				if q.terrain.clear(w, movementContactBox(x, y, z, .3, 1.8)) != allowed || s.playerCanFit(q, 0) != allowed {
					t.Fatalf("workers=%d step=%d player=%d", workers, step, i)
				}
			}
		}
	}
}

func TestPlayerTerrainExactFallback(t *testing.T) {
	s := newPoseScanServer(t)
	q := newPoseScanPlayer(s, .5, .5)
	d := q.dimension()
	rng := rand.New(rand.NewPCG(654321, 321123))
	states := []world.Block{world.Stone, mkBlockState(t, "oak_fence", nil), mkBlockState(t, "stone_slab", map[string]string{"type": "top"}), mkBlockState(t, "oak_trapdoor", map[string]string{"open": "true"}), mkBlockState(t, "pointed_dripstone", nil), mkBlockState(t, "snow", nil)}
	clears, hits := 0, 0
	for trial := range 128 {
		x, z := float64(rng.IntN(80)-40)+rng.Float64(), float64(rng.IntN(80)-40)+rng.Float64()
		y := float64(poseScanFixtureY)
		d.w.Restore(nil)
		for i := 0; i < trial%5; i++ {
			p := world.Pos{X: int(math.Floor(x)) - 1 + rng.IntN(3), Y: int(y) - 1 + rng.IntN(4), Z: int(math.Floor(z)) - 1 + rng.IntN(3)}
			d.w.SetBlock(p, states[rng.IntN(len(states))])
		}
		var c playerTerrain
		c.prepare(d.w, x, y, z)
		for range 32 {
			nx, ny, nz := x+rng.Float64()*1.6-.8, y+rng.Float64()*.4, z+rng.Float64()*1.6-.8
			scale := float32(.15 + 1.65*rng.Float64())
			h, height := playerPoseDimsAtScale(int32(rng.IntN(6)), scale)
			next := movementContactBox(nx, ny, nz, h, height)
			exact := s.playerBoxCollidesInDimension(d, x, y, z, nx, ny, nz, h, height)
			if exact {
				hits++
			}
			if c.clear(d.w, next) {
				clears++
				if exact || playerPoseBlockCollision(q, next) {
					t.Fatalf("false clear trial=%d box=%v", trial, next)
				}
			}
		}
	}
	t.Logf("cleared=%d exact collisions=%d", clears, hits)
	if clears < 600 || hits < 30 {
		t.Fatal("too few clear and blocked motions")
	}
}

func BenchmarkPlayerTerrain(b *testing.B) {
	s := newPoseScanServer(b)
	q := newPoseScanPlayer(s, .5, .5)
	for _, cached := range []bool{false, true} {
		name := "live"
		if cached {
			name = "prepared"
			q.terrain.prepare(q.world(), .5, poseScanFixtureY, .5)
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if !s.playerCanFit(q, 3) || !s.playerCanFit(q, 0) {
					b.Fatal("fixture blocked")
				}
			}
		})
	}
}
