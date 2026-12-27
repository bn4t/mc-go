package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestShaftContactGeometry(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dimensionByName(dimOverworld)
	p := world.Pos{X: -7, Y: 134, Z: -4}
	gate := mkBlockState(t, "oak_fence_gate", map[string]string{"facing": "east", "open": "false"})
	d.w.SetBlock(p, gate)
	b := s.borderFor(dimOverworld)
	b.centerX, b.centerZ = -8, -5
	b.resize(6, 0)
	type vec = [3]float64
	from, to := vec{-8, 134.75, -3.5}, vec{-4, 134.75, -3.5}
	hit, bounced := s.projectileTrace(d, from, to)
	if bounced || hit.miss || hit.pos != p || hit.loc != (vec{-6.625, 134.75, -3.5}) {
		t.Fatalf("closed gate: %+v bounce %t", hit, bounced)
	}
	shaft := &Entity{Type: mustEntityType("arrow"), Dim: dimOverworld, X: -6.5, Y: 134.75, Z: -3.5}
	if !s.shaftInsideBlock(d, shaft) {
		t.Fatal("missed gate")
	}
	shaft.X = -6.375
	if s.shaftInsideBlock(d, shaft) {
		t.Fatal("upper face is outside")
	}
	open, _ := world.WithProperty(gate, "open", "true")
	d.w.SetBlock(p, open)
	hit, bounced = s.projectileTrace(d, from, to)
	if !bounced || hit.loc != (vec{-5 - float64(float32(.00001)), 134.75, -3.5}) {
		t.Fatalf("open gate: %+v bounce %t", hit, bounced)
	}
	hit, bounced = s.projectileTrace(d, to, from)
	if bounced || !hit.miss || hit.loc != from {
		t.Fatalf("re-entry: %+v bounce %t", hit, bounced)
	}
}

func TestShaftSupportChange(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dimensionByName(dimOverworld)
	p := world.Pos{X: 8, Y: 136, Z: 8}
	slab := mkBlockState(t, "stone_slab", map[string]string{"type": "bottom"})
	d.w.SetBlock(p, slab)
	e := s.entities.Spawn(&Entity{Type: mustEntityType("spectral_arrow"), Dim: dimOverworld, X: 6.5, Y: 136.25, Z: 8.5, MotionX: 4})
	s.arrowTickStep()
	if !e.arrowStuck || !e.arrowHasBlock || e.arrowStuckBlock != slab || e.X != 7.949999999254942 || e.arrowShake != 7 || e.MotionX != 0 {
		t.Fatalf("hit %v state %v x %.16g shake %d vx %g", e.arrowStuck, e.arrowStuckBlock, e.X, e.arrowShake, e.MotionX)
	}
	s.arrowTickStep()
	if !e.arrowStuck || e.arrowLife != 1 || e.arrowShake != 6 {
		t.Fatalf("supported: stuck %v life %d shake %d", e.arrowStuck, e.arrowLife, e.arrowShake)
	}
	top, _ := world.WithProperty(slab, "type", "top")
	d.w.SetBlock(p, top)
	s.arrowTickStep()
	if e.arrowStuck || e.arrowLife != 0 || e.MotionY != 0 {
		t.Fatalf("released: stuck %v life %d vy %g", e.arrowStuck, e.arrowLife, e.MotionY)
	}
	s.arrowTickStep()
	if e.MotionY != -.05 || e.Y != 136.25 {
		t.Fatalf("first free tick: y %g vy %g", e.Y, e.MotionY)
	}
}
