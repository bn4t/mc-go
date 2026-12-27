package server

import "testing"

func TestIncomingShaftDamage(t *testing.T) {
	s := simulationTestServer(t)
	for _, tc := range []struct {
		kind  string
		speed float64
		base  any
		want  float32
	}{
		{"arrow", .5, nil, 1},
		{"arrow", .50000002, nil, 1},
		{"arrow", .50000003, nil, 2},
		{"arrow", 1.00000002, nil, 2},
		{"arrow", 1.00000006, nil, 3},
		{"spectral_arrow", 1.51, nil, 4},
		{"spectral_arrow", 1.5, 1.333333334, 3},
		{"arrow", .451, int8(0), 0},
		{"arrow", 3, -2.0, 0},
		{"trident", .5, 0.0, 8},
		{"trident", 3, 17.0, 8},
	} {
		e := &Entity{Type: mustEntityType(tc.kind), MotionZ: tc.speed}
		s.loadProjectileFlight(e, map[string]any{"damage": tc.base})
		if got := e.shaftDamage(); got != tc.want {
			t.Error(tc, got)
		}
		s.loadProjectileFlight(e, nil)
		if e.arrowBaseDamage() != 2 {
			t.Fatal("stale damage", tc)
		}
	}
}

func TestShaftImpactOrder(t *testing.T) {
	for _, kind := range []string{"arrow", "spectral_arrow", "trident"} {
		s := simulationTestServer(t)
		body := func(z float64) *Entity {
			return s.entities.Spawn(&Entity{Type: mustEntityType("villager"), Dim: dimOverworld, X: 8.5, Y: 136, Z: z, Living: true, Health: 20, MaxHealth: 20, NoAI: true, NoGravity: true})
		}
		far, near := body(10.5), body(8.5)
		shooter := body(5.5)
		shooter.X = 4.5
		shot := s.entities.Spawn(&Entity{Type: mustEntityType(kind), Dim: dimOverworld, X: 8.79, Y: 136.3, Z: 7.75, MotionZ: 3, arrowShooter: shooter.ID})
		s.arrowTickStep()
		want := float32(14)
		if kind == "trident" {
			want = 12
		}
		if near.Health != want || near.MotionX != 0 || near.MotionZ != .4000000059604645 || far.Health != 20 || far.MotionZ != 0 || near.LastDamageCause != shooter.ID || near.LastDamageDirect != shot.ID {
			t.Fatalf("%s health %g %g impulse %g %g source %d %d", kind, near.Health, far.Health, near.MotionX, near.MotionZ, near.LastDamageCause, near.LastDamageDirect)
		}
		_, live := s.entities.Get(shot.ID)
		if live != (kind == "trident") {
			t.Fatal(kind, "survived", live)
		}
		if live {
			if !shot.tridentDealt || shot.Z != 8.199999988079071 || shot.MotionZ != -.029700000286102295 {
				t.Fatal("rebound", shot.tridentDealt, shot.Z, shot.MotionZ)
			}
			shot.MotionZ = 4
			s.arrowTickStep()
			if shot.Z != 12.199999988079071 || far.Health != 20 {
				t.Fatal("second hit", shot.Z, far.Health)
			}
		}
	}
}

func TestSpentTridentFlight(t *testing.T) {
	s := simulationTestServer(t)
	e := &Entity{Type: mustEntityType("trident"), ID: 42}
	for _, tc := range []struct {
		raw  any
		want bool
	}{
		{int8(1), true}, {int32(256), false}, {.9, false}, {-.1, true}, {nil, false},
	} {
		s.loadProjectileFlight(e, map[string]any{"DealtDamage": tc.raw})
		if e.tridentDealt != tc.want || e.shaftCause() != 42 {
			t.Fatal(tc, e.tridentDealt, e.shaftCause())
		}
	}
}
