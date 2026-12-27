package server

import (
	"math"
	"math/rand/v2"
	"testing"

	"mc-go/internal/world"
)

func TestPreparedPlayerContact(t *testing.T) {
	s := newPoseScanServer(t)
	const x, y, z = -.5, poseScanFixtureY, 16.5
	q := newPoseScanPlayer(s, x, z)
	w := q.world()
	p := world.Pos{X: -1, Y: y, Z: 16}
	below := p
	below.Y--
	w.SetBlock(below, world.Stone)
	q.terrain.prepare(w, x, y, z)
	box := s.playerBodyBox(q, x, y, z)
	if !q.terrain.fluidFree(w, box) || q.touchesTravelFluid(w, box) {
		t.Fatal("expected dry body")
	}
	if pos, ok := q.terrain.support(w, x, y, z, .3); !ok || pos != below || !s.playerHasFootSupportAt(q, x, y, z) {
		t.Fatal("lost full support")
	}
	if _, ok := q.terrain.support(w, x, math.Nextafter(y, 0), z, .3); ok {
		t.Fatal("rounded foot height")
	}
	w.SetBlock(below, world.Air)
	if _, ok := q.terrain.support(w, x, y, z, .3); ok || s.playerHasFootSupportAt(q, x, y, z) {
		t.Fatal("stale support after removal")
	}
	for _, b := range []world.Block{
		mkBlockState(t, "water", nil), mkBlockState(t, "lava", nil), mkBlockState(t, "bubble_column", nil),
		mkBlockState(t, "seagrass", nil), mkBlockState(t, "oak_slab", map[string]string{"waterlogged": "true"}),
	} {
		w.SetBlock(p, world.Air)
		q.terrain.prepare(w, x, y, z)
		if !q.terrain.fluidFree(w, box) {
			t.Fatal("dry reset")
		}
		w.SetBlock(p, b)
		for trial := range 2 {
			if trial == 1 {
				q.terrain.prepare(w, x, y, z)
			}
			if q.terrain.fluidFree(w, box) || !q.touchesTravelFluid(w, box) {
				t.Fatalf("missed fluid %d pass %d", b, trial)
			}
			q.fallDistance = 15
			s.refreshPlayerFallWater(q, w, insetPlayerFluidBox(box), y)
			water := touchesFluidVolume(w, insetPlayerFluidBox(box), fluidWater)
			if q.inWater != water || (q.fallDistance == 0) != water {
				t.Fatal("different water or fall reset", b)
			}
		}
	}
	w.SetBlock(p, world.Air)
	w.SetBlock(below, mkBlockState(t, "water", nil))
	q.terrain.prepare(w, x, y, z)
	lowered := s.playerBodyBox(q, x, y-.5, z)
	if !q.terrain.fluidFree(w, box) || q.terrain.fluidFree(w, lowered) || !q.touchesTravelFluid(w, lowered) {
		t.Fatal("lower wet layer")
	}
	outside := world.Pos{X: p.X + 3, Y: y, Z: p.Z}
	w.SetBlock(outside, mkBlockState(t, "water", nil))
	q.terrain.prepare(w, x, y, z)
	edge := s.playerBodyBox(q, x+2.49, y, z)
	if q.terrain.fluidFree(w, edge) || !q.touchesTravelFluid(w, edge) {
		t.Fatal("outside prepared columns")
	}
}

func TestPreparedContactAgainstLive(t *testing.T) {
	s := newPoseScanServer(t)
	const y = poseScanFixtureY
	q := newPoseScanPlayer(s, .5, .5)
	d := q.dimension()
	rng := rand.New(rand.NewPCG(3812, 914))
	states := []world.Block{world.Air, world.Stone, mkBlockState(t, "oak_fence", nil), mkBlockState(t, "stone_slab", nil), mkBlockState(t, "water", nil), mkBlockState(t, "lava", nil)}
	grounded, dry, wet := 0, 0, 0
	for trial := range 96 {
		d.w.Restore(nil)
		x, z := rng.IntN(70)-35, rng.IntN(70)-35
		for dx := -1; dx <= 1; dx++ {
			for dz := -1; dz <= 1; dz++ {
				b := world.Stone
				if trial%4 != 0 {
					b = states[rng.IntN(len(states))]
				}
				d.w.SetBlock(world.Pos{X: x + dx, Y: y - 1, Z: z + dz}, b)
			}
		}
		if trial%3 == 0 {
			d.w.SetBlock(world.Pos{X: x, Y: y, Z: z}, states[4+trial%2])
		}
		q.terrain.prepare(d.w, float64(x), y, float64(z))
		for i := range 48 {
			a, b := float64(x)-1+rng.Float64()*3, float64(z)-1+rng.Float64()*3
			if i == 0 {
				a, b = float64(x), float64(z)
			}
			half := .02 + rng.Float64()*.77
			box := cellBox{a - half, y, b - half, a + half, y + 1.8, b + half}
			contact := playerTouchesTravelFluid(d.w, box)
			if contact {
				wet++
			}
			if q.terrain.fluidFree(d.w, box) {
				dry++
			}
			if q.touchesTravelFluid(d.w, box) != contact {
				t.Fatalf("wrong contact %d/%d", trial, i)
			}
			if _, ok := q.terrain.support(d.w, a, y, b, half); ok {
				grounded++
				if _, want := s.findFootSupportAt(d, a, y, b, half, playerPoseContext(q), false); !want {
					t.Fatalf("false support %d/%d", trial, i)
				}
			}
		}
	}
	t.Logf("dry=%d wet=%d supported=%d", dry, wet, grounded)
	if dry < 1000 || wet < 100 || grounded < 800 {
		t.Fatal("insufficient contact cases")
	}
}

func BenchmarkPreparedPlayerContact(b *testing.B) {
	s := newPoseScanServer(b)
	q := newPoseScanPlayer(s, .5, .5)
	const y = poseScanFixtureY
	w := q.world()
	w.SetBlock(world.Pos{X: 0, Y: y - 1, Z: 0}, world.Stone)
	for _, name := range []string{"live", "prepared"} {
		b.Run(name, func(b *testing.B) {
			if name == "prepared" {
				q.terrain.prepare(w, .5, y, .5)
			}
			b.ReportAllocs()
			for b.Loop() {
				if !s.playerHasFootSupportAt(q, .5, y, .5) || q.touchesTravelFluid(w, s.playerBodyBox(q, .5, y, .5)) {
					b.Fatal("unexpected contact")
				}
			}
		})
	}
}
