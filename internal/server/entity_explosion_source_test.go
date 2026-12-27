package server

import "testing"

func TestPrimedTNTAndMobTickOrder(t *testing.T) {
	for _, first := range []bool{false, true} {
		s := simulationTestServer(t)
		d := s.dims[dimOverworld]
		spawn := func(kind string, x float64) *Entity {
			e, ok := s.summonMobRawSpawn(d, kind, x, 132, 10.5, true, false)
			if !ok {
				t.Fatal(kind)
			}
			e.NoGravity = true
			return e
		}
		var src *Entity
		if first {
			src = spawn("tnt", 10.5)
		}
		victim := spawn("iron_golem", 14.5)
		if !first {
			src = spawn("tnt", 10.5)
		}
		src.Fuse = 1
		s.mobTickWithItems(nil)
		if _, ok := s.entities.GetPtr(src.ID); ok || src.Y != 132 {
			t.Fatalf("source first %t, retained %t, height %.12f", first, ok, src.Y)
		}
		age := int16(10)
		if first {
			age--
		}
		if victim.Health != float32(78.00328) || int16(victim.HurtTime) != age {
			t.Errorf("source first %t, health %v, hurt %d", first, victim.Health, victim.HurtTime)
		}
	}
}

func TestPrimedTNTDormantCountdown(t *testing.T) {
	s := simulationTestServer(t)
	e, ok := s.summonMobRawSpawn(s.dims[dimOverworld], "tnt", 5, 145, 5, false, false)
	if !ok {
		t.Fatal("TNT")
	}
	e.Dormant = true
	s.mobTickWithItems(nil)
	if e.Fuse != 80 || e.Y != 145 {
		t.Fatalf("dormant TNT fuse %d height %g", e.Fuse, e.Y)
	}
	e.Dormant = false
	s.mobTickWithItems(nil)
	if e.Fuse != 79 || e.Y != 144.96 {
		t.Fatalf("active TNT fuse %d height %g", e.Fuse, e.Y)
	}
}
