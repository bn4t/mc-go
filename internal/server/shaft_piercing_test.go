package server

import (
	"slices"
	"testing"
)

func TestPiercingFlightBudget(t *testing.T) {
	s := simulationTestServer(t)
	body := func(z float64) *Entity {
		return s.entities.Spawn(&Entity{Type: mustEntityType("villager"), Dim: dimOverworld, X: 8.5, Y: 136, Z: z, Living: true, Health: 20, MaxHealth: 20, NoAI: true, NoGravity: true})
	}
	last, mid, first := body(12.5), body(10.5), body(8.5)
	e := s.entities.Spawn(&Entity{Type: mustEntityType("arrow"), Dim: dimOverworld, X: 8.5, Y: 136.3, Z: 7.75, MotionZ: 2, arrowPierce: 1})
	s.arrowTickStep()
	if first.Health != 16 || mid.Health != 20 || e.Z != 9.75 || !slices.Equal(e.arrowPassed, []int32{first.ID}) {
		t.Fatal("first", e.Z, e.arrowPassed, first.Health, mid.Health)
	}
	s.arrowTickStep()
	if mid.Health != 16 || last.Health != 20 || e.Z != 11.730000019073486 || !slices.Equal(e.arrowPassed, []int32{first.ID, mid.ID}) {
		t.Fatal("second", e.Z, e.arrowPassed, mid.Health, last.Health)
	}
	s.arrowTickStep()
	if _, exists := s.entities.Get(e.ID); exists || last.Health != 20 {
		t.Fatal("over budget", exists, last.Health)
	}
}

func TestPiercingDataEdits(t *testing.T) {
	s := simulationTestServer(t)
	e := &Entity{Type: mustEntityType("spectral_arrow"), arrowPassed: []int32{7, 11}}
	for _, l := range []struct {
		raw   any
		level int32
	}{
		{int32(257), 1}, {-.1, -1}, {1.9, 1}, {int32(256), 0}, {int8(3), 3}, {nil, 0},
	} {
		s.loadProjectileFlight(e, map[string]any{"PierceLevel": l.raw})
		if e.arrowPierce != l.level || e.shaftFields().pierce != byte(l.level) || !slices.Equal(e.arrowPassed, []int32{7, 11}) {
			t.Fatal(l, e.arrowPierce, e.shaftFields(), e.arrowPassed)
		}
	}
}

func TestPiercingReversedSpeed(t *testing.T) {
	s := simulationTestServer(t)
	body := func(z float64, immune bool) *Entity {
		return s.entities.Spawn(&Entity{Type: mustEntityType("villager"), Dim: dimOverworld, X: 8.5, Y: 136, Z: z, Living: true, Health: 20, MaxHealth: 20, NoAI: true, NoGravity: true, Invulnerable: immune})
	}
	far, near := body(10.5, false), body(8.5, true)
	e := s.entities.Spawn(&Entity{Type: mustEntityType("arrow"), Dim: dimOverworld, X: 8.5, Y: 136.3, Z: 7.75, MotionZ: 4, arrowPierce: 1})
	s.arrowTickStep()
	if e.Z != 11.75 || e.MotionY != -.05 || e.MotionZ != -.3960000038146973 || near.Health != 20 || far.Health != 19 || far.MotionZ != -.4000000059604645 {
		t.Fatal(e.Z, e.MotionY, e.MotionZ, near.Health, far.Health, far.MotionZ)
	}
}

func TestShaftDataReadback(t *testing.T) {
	s := simulationTestServer(t)
	e := s.entities.Spawn(&Entity{Type: mustEntityType("trident"), Dim: dimOverworld, X: 8.5, Y: 136.3, Z: 7.75})
	save := entitySaveMap(e, 0, s.entities).m
	save["PierceLevel"] = int32(257)
	save["damage"] = float32(1.5)
	save["DealtDamage"] = int32(256)
	s.applyEntitySave(e, save)
	got := entitySaveMap(e, 0, s.entities).m
	if got["PierceLevel"] != int8(1) || got["damage"] != float64(1.5) || got["DealtDamage"] != int8(0) {
		t.Fatal(got["PierceLevel"], got["damage"], got["DealtDamage"])
	}
	e.tridentDealt = true
	e.arrowPierce = 0
	got = entitySaveMap(e, 0, s.entities).m
	if got["PierceLevel"] != int8(0) || got["DealtDamage"] != int8(1) {
		t.Fatal("stale edit", got["PierceLevel"], got["DealtDamage"])
	}
}
