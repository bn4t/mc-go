package server

import (
	"math"
	"testing"

	"mc-go/internal/world"
)

func TestMobLandingDustCount(t *testing.T) {
	for _, c := range []struct {
		dist, safe float64
		count      int32
	}{
		{-1, 3, 0}, {0, 3, 0}, {3.999998999, 3, 0}, {3.999999, 3, 40}, {4, 3, 40},
		{7.25, .25, 100}, {7.25, .5, 90}, {7.25, 6.25, 40}, {7.25, 6.26, 0},
		{37, 3, 370}, {38, 3, 375}, {1e9, 3, 375}, {math.MaxFloat64, 3, 375},
	} {
		if got := mobLandingDustCount(c.dist, c.safe); got != c.count {
			t.Errorf("distance %g safe %g gave %d, want %d", c.dist, c.safe, got, c.count)
		}
	}
}

func TestLivingSlabLanding(t *testing.T) {
	s := simulationTestServer(t)
	w := s.dims[dimOverworld].w
	for _, block := range []string{"oak_slab", "waxed_cut_copper_slab", "stone_slab"} {
		slab, ok := world.BlockState(block)
		if !ok {
			t.Fatal(block)
		}
		for _, tc := range []struct {
			kind   string
			height float64
		}{{"bottom", .5}, {"top", 1}, {"double", 1}} {
			state, ok := world.WithProperty(slab, "type", tc.kind)
			if !ok {
				t.Fatalf("%s type %s", block, tc.kind)
			}
			w.SetBlock(world.Pos{Y: 161}, state)
			e := s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Dim: dimOverworld, Living: true, MaxHealth: 10, Health: 10, X: .5, Y: 162.125, Z: .5, MotionY: -1, FallDist: 3.5})
			s.mobAirTravel(e, w, "pig", [2]float64{.9, .9}, .6)
			wantHP := float32(10)
			if tc.height == .5 {
				wantHP = 9
			}
			if !e.Grounded || e.Y != 161+tc.height || e.Health != wantHP || e.FallDist != 0 {
				t.Errorf("%s %s ground %v Y %g health %g distance %g", block, tc.kind, e.Grounded, e.Y, e.Health, e.FallDist)
			}
		}
	}
}

func TestMobLandingDustPosition(t *testing.T) {
	for _, c := range []struct {
		x, z   float64
		bx, bz int
		dx, dz float64
	}{
		{-7.5, 4.5, -8, 4, -7.5, 4.5},
		{-4.5, 4.75, -5, 5, -4.5, 5},
		{-1.375, 4.75, -2, 5, -1.4166666666666667, 5},
		{1.95, 4.5, 2, 4, 2, 4.5},
		{10.625, 4.75, 10, 5, 10.583333333333334, 5},
	} {
		e := &Entity{X: c.x, Y: -60, Z: c.z}
		foot := world.Pos{X: c.bx, Y: -61, Z: c.bz}
		if got := mobLandingDustPosition(e, foot); got != [3]float64{c.dx, -60, c.dz} {
			t.Errorf("at %g %g on %v got %v", c.x, c.z, foot, got)
		}
	}
}

func TestMobJumpBoostSafeDistance(t *testing.T) {
	s := New("unused")
	e := s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Living: true, Health: 10, MaxHealth: 10})
	id, _ := MobEffectID("jump_boost")
	check := func(want float64) {
		t.Helper()
		if got := s.mobAttr(e, "pig", "safe_fall_distance", 3); got != want {
			t.Fatalf("safe distance %g want %g", got, want)
		}
	}
	s.mobGiveEffect(e, id, 1, 100, false)
	check(5)
	s.mobGiveEffect(e, id, 2, 5, false)
	check(6)
	s.clock.count = 5
	s.mobEffectTickStep()
	check(5)
	delete(e.AttrMods["safe_fall_distance"], "minecraft:effect.jump_boost")
	check(3)
	s.mobClearEffect(e, id)
	check(3)
	s.mobGiveEffect(e, id, 2, 2, false)
	check(6)
	s.clock.count += 2
	s.mobEffectTickStep()
	check(3)
}
