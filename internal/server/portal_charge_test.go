package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestNetherPortalContactBounds(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "PortalBounds")
	s.simulationAction(func() {
		cell := world.Pos{X: -17, Y: 162, Z: -33}
		s.world.SetBlock(cell, world.BlockStateMust("nether_portal"))
		e, ok := s.entities.GetPtr(p.entityID.Load())
		if !ok {
			t.Fatal("missing player")
		}
		at := func(x, y, z float64) [3]float64 { return [3]float64{-16.5 + x, 162 + y, -32.5 + z} }
		check := func(from, to [3]float64, want bool) {
			t.Helper()
			pos, hit := s.playerNetherPortalContact(p, from, to)
			if hit != want || hit && pos != cell {
				t.Fatalf("pose %d scale %g %v to %v: %v at %v", e.Pose, p.collisionScale, from, to, hit, pos)
			}
		}
		for _, tc := range []struct {
			pose  int32
			scale float32
			point [3]float64
			hit   bool
		}{
			{0, 1, at(-.79999, 0, 0), true},
			{0, 1, at(-.799991, 0, 0), false},
			{0, 1, at(0, -1.6, 0), true},
			{5, 1, at(0, -1.6, 0), false},
			{5, 2, at(0, -2.9, 0), true},
			{3, 1, at(0, -1, 0), false},
			{3, 2, at(0, -1, 0), true},
			{0, .5, at(0, -1, 0), false},
		} {
			e.Pose, p.collisionScale = tc.pose, tc.scale
			check(tc.point, tc.point, tc.hit)
		}
		e.Pose, p.collisionScale = 0, 1
		from, to := at(-1, 0, 0), at(1, 0, 2)
		check(from, to, true)
		check(to, from, false)
		check(from, at(1, 0, 2.001), false)
		check(at(-1, 2, 0), at(1, 0, 0), true)
		check(at(1, 0, 0), at(-1, 2, 0), false)
		check(at(-1, 0, -1), at(1, 0, 1), false)
	})
}

func TestPortalCrossingConsumedOnce(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "OneCrossing")
	s.simulationAction(func() {
		p.active.Store(true)
		defer p.active.Store(false)
		p.setPos(12.5, 162, 8.5, 0, 0, false)
		src := world.Pos{X: 11, Y: 162, Z: 8}
		p.portalCooldownTicks = 4
		p.portalCharge = portalCharge{crossed: true, crossing: src}
		s.portalTickStep()
		if p.portalCooldownTicks != playerPortalCooldown || p.portalCharge != (portalCharge{}) {
			t.Fatalf("crossing while cooling: %d %+v", p.portalCooldownTicks, p.portalCharge)
		}
		s.portalTickStep()
		if p.portalCooldownTicks != playerPortalCooldown-1 {
			t.Fatalf("exit retained contact, cooldown %d", p.portalCooldownTicks)
		}
		p.portalCooldownTicks = 0
		p.portalCharge = portalCharge{crossed: true, crossing: src}
		s.portalTickStep()
		if p.portalCharge != (portalCharge{pending: true, entry: src}) {
			t.Fatalf("lost crossing %+v", p.portalCharge)
		}
		p.riding.Store(34)
		p.portalCooldownTicks = 2
		s.portalTickStep()
		if p.portalCharge != (portalCharge{}) || p.portalCooldownTicks != 1 {
			t.Fatal("passenger contact or cooldown")
		}
		p.riding.Store(0)
		p.portalCharge = portalCharge{pending: true, entry: src}
		p.dead = true
		s.portalTickStep()
		if p.portalCharge != (portalCharge{}) {
			t.Fatal("stale contact after death")
		}
	})
}

func TestPortalChargeFrame(t *testing.T) {
	source := world.Pos{X: -1, Y: 69, Z: 16}
	for _, delay := range []int{0, 1, 5, 8, 9, 80} {
		var timer portalCharge
		for i := 0; i <= delay; i++ {
			if _, ready := timer.advance(source, true, delay); ready {
				t.Fatalf("delay %d fired at frame %d", delay, i)
			}
		}
		at, ready := timer.advance(world.Pos{}, false, delay)
		if !ready || at != source || timer != (portalCharge{}) {
			t.Fatalf("delay %d at frame %d: ready=%v entry=%v next=%+v", delay, delay+1, ready, at, timer)
		}
	}
}

func TestPortalChargeDecay(t *testing.T) {
	var timer portalCharge
	pos := world.Pos{X: 7, Y: 4, Z: -3}
	for range 8 {
		timer.advance(pos, true, 80)
	}
	timer.advance(pos, false, 80)
	for _, want := range []int{4, 0, 0} {
		if _, ready := timer.advance(pos, false, 80); ready || timer.elapsed != want {
			t.Fatalf("decay to %d: %+v", want, timer)
		}
	}
}
