package server

import "testing"

func TestWindBurstMobVelocity(t *testing.T) {
	s := simulationTestServer(t)
	spawn := func() *Entity {
		return s.entities.Spawn(&Entity{
			Type: mustEntityType("iron_golem"), Living: true, Health: 100, MaxHealth: 100,
			Dim: dimOverworld, X: 10.5, Y: 132, Z: 10.5, NoAI: true,
		})
	}
	moving, immune, resistant, parked, dying, other := spawn(), spawn(), spawn(), spawn(), spawn(), spawn()
	moving.MotionX, moving.MotionY, moving.MotionZ = .1, -.2, .3
	const attr = "explosion_knockback_resistance"
	immune.AttrBase = map[string]float64{attr: 1}
	resistant.AttrBase = map[string]float64{attr: .25}
	resistant.AttrMods = map[string]map[string]attrMod{attr: {"test:wind": {value: .5}}}
	parked.Dormant, dying.Dying, other.Dim = true, true, dimNether
	charge := s.entities.Spawn(&Entity{Type: mustEntityType("wind_charge"), Dim: dimOverworld})
	s.windBurst(charge, 8.5, 132.25, 10.5)
	if _, ok := s.entities.GetPtr(charge.ID); ok {
		t.Fatal("charge survived")
	}
	x, y := .1366381055493199, .13971246813650967
	for _, c := range []struct {
		e    *Entity
		v    [3]float64
		sync bool
	}{
		{moving, [3]float64{x + .1, y - .2, .3}, true},
		{resistant, [3]float64{x * .25, y * .25, 0}, true},
		{immune, [3]float64{}, true},
		{dying, [3]float64{}, false},
		{parked, [3]float64{}, false},
		{other, [3]float64{}, false},
	} {
		e := c.e
		got := [3]float64{e.MotionX, e.MotionY, e.MotionZ}
		if got != c.v || e.NeedsSync != c.sync || e.Health != 100 || e.HurtTime != 0 {
			t.Errorf("mob %d health %g hurt %d velocity %v sync %t want %v %t", e.ID, e.Health, e.HurtTime, got, e.NeedsSync, c.v, c.sync)
		}
	}
}

func TestWindBurstRadiusPrecision(t *testing.T) {
	s := simulationTestServer(t)
	r, k, _ := explodeProfile(&Entity{Type: mustEntityType("wind_charge")})
	f := blastForce{dim: s.dims[dimOverworld], origin: [3]float64{8.5, 132.25, 10.5}, reach: 2 * r, multiplier: k}
	e := &Entity{Type: mustEntityType("pig"), Living: true, X: 10.8869437, Y: 132, Z: 10.5}
	if _, got, ok := s.mobBlastImpulse(f, e); !ok || got != [3]float64{2.389195048396779e-08, 5.154857300348693e-09, 0} {
		t.Fatalf("just inside %v %t", got, ok)
	}
	e.X = 10.8869438
	if _, _, ok := s.mobBlastImpulse(f, e); ok {
		t.Fatal("beyond measured reach")
	}
}
