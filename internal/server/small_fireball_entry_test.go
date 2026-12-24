package server

import "testing"

func TestSmallFireballTargetFraction(t *testing.T) {
	e := &Entity{Type: mustEntityType("small_fireball"), TicksLived: 1, X: 9, Y: 1, Z: 0}
	left := 8.5 - float64(float32(.6))*.5
	for _, tc := range []struct {
		x, end, z float64
		ticks     int32
		hit       bool
	}{
		{8.5, 9, 0, 1, false}, // already inside the target
		{8.2, 9, 0, 1, false},
		{left, 9, 0, 1, false},
		{8.19999998, 9, 0, 1, true},
		{8, left, 0, 1, false}, // endpoint alone
		{8, 9, .30000005, 1, true},
		{8, 9, .30000013, 1, false},
		{8, 9, .39, 3, false},
		{8, 9, .39, 4, true},
		{7, 9, .58, 8, true},
		{7, 9, .61, 100, false},
	} {
		e.X, e.Z, e.TicksLived = tc.end, tc.z, tc.ticks
		f, ok := projectileTargetFraction(e, tc.x, 1, tc.z, 8.5, 0, 0, .6, 1.95)
		if tc.hit != ok || ok && !(f > 0 && f < 1) {
			t.Errorf("sweep %+v returned %g %t", tc, f, ok)
		}
	}
}

func TestSmallFireballFirstBody(t *testing.T) {
	s := simulationTestServer(t)
	at := func(x float64) *Entity {
		return s.entities.Spawn(&Entity{Type: mustEntityType("villager"), Living: true, Health: 20, MaxHealth: 20, X: x, Y: 160, Z: 1, Dim: dimOverworld, NoAI: true, Silent: true})
	}
	far, origin, near := at(7), at(1), at(4)
	shot := s.entities.Spawn(&Entity{Type: mustEntityType("small_fireball"), X: 9, Y: 161, Z: 1, Dim: dimOverworld, TicksLived: 1})
	if !s.fireballCollide(shot, 1, 161, 1) {
		t.Fatal("no contact")
	}
	if near.Health != 15 || near.FireTicks != 100 || far.Health != 20 || far.FireTicks != 0 || origin.Health != 20 || origin.FireTicks != 0 {
		t.Errorf("health and fire of origin, near and far = %g/%d %g/%d %g/%d", origin.Health, origin.FireTicks, near.Health, near.FireTicks, far.Health, far.FireTicks)
	}
}
