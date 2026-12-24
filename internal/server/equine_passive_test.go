package server

import "testing"

func TestEquineRecoveryRange(t *testing.T) {
	s := simulationTestServer(t)
	for _, name := range []string{"horse", "donkey", "mule", "camel", "camel_husk", "llama", "trader_llama", "skeleton_horse", "zombie_horse"} {
		e := s.entities.Spawn(&Entity{Dim: dimOverworld, Type: mustEntityType(name), Living: true, NoAI: true, Invulnerable: true, Health: 4, MaxHealth: 10})
		e.MetaDirty = false
		draws := 0
		pick := func(n int) int {
			if n != 900 {
				t.Fatalf("%s bound %d", name, n)
			}
			draws++
			return draws % 900
		}
		for range 899 {
			s.tryEquineRecovery(e, name, pick)
		}
		if draws != 899 || e.Health != 4 || e.MetaDirty {
			t.Fatalf("%s before winning roll health %g draws %d dirty %t", name, e.Health, draws, e.MetaDirty)
		}
		s.tryEquineRecovery(e, name, pick)
		if draws != 900 || e.Health != 5 || !e.MetaDirty {
			t.Fatalf("%s after winning roll health %g draws %d dirty %t", name, e.Health, draws, e.MetaDirty)
		}
		e.Health = 9.5
		s.tryEquineRecovery(e, name, func(int) int { return 0 })
		if e.Health != 10 {
			t.Fatalf("%s health %g exceeds cap", name, e.Health)
		}
	}
}

func TestEquineRecoveryGuards(t *testing.T) {
	s := simulationTestServer(t)
	for _, tc := range []struct {
		name string
		hp   float32
		dead bool
		dt   int32
	}{
		{"cow", 4, false, 0}, {"camel", 0, false, 0}, {"horse", 4, true, 0}, {"llama", 4, false, 1}, {"camel", 4, false, -2},
	} {
		e := s.entities.Spawn(&Entity{Dim: dimOverworld, Type: mustEntityType(tc.name), Living: true, Health: tc.hp, MaxHealth: 10, Dying: tc.dead, deathTicks: tc.dt})
		s.tryEquineRecovery(e, tc.name, func(int) int { t.Fatalf("unexpected heal roll for %+v", tc); return 0 })
		if e.Health != tc.hp {
			t.Fatal("ineligible body was healed")
		}
	}
}

func TestLiveDeathTimeContinuity(t *testing.T) {
	s := nativeSaveTestServer(t)
	e, ok := s.summonMobRawSpawn(s.dims[dimOverworld], "camel", 8.5, 8, 9.5, false, false)
	if !ok {
		t.Fatal("camel summon failed")
	}
	uuid := e.UUID
	save := entitySaveMap(e, s.clock.count, s.entities).m
	save["DeathTime"] = float64(-1.2)
	save["Health"] = float32(4)
	save["NoAI"] = int8(1)
	save["NoGravity"] = int8(1)
	s.applyEntitySave(e, save)
	check := func(want int16) {
		t.Helper()
		row := entitySaveMap(e, s.clock.count, s.entities).m
		if e.Dying || e.Health != 4 || e.deathTicks != int32(want) || row["DeathTime"] != want || row["Health"] != float32(4) {
			t.Fatalf("dt=%v want %d health=%v dying=%t", row["DeathTime"], want, row["Health"], e.Dying)
		}
	}
	check(-2)
	s.mobTickStep()
	check(-2)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	loaded := nativeSaveTestServer(t)
	loaded.WorldDir = s.WorldDir
	if err := loaded.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	s = loaded
	e = tagBodyByUUID(t, s, uuid)
	check(-2)
	s.mobTickStep()
	check(-2)
	save = entitySaveMap(e, s.clock.count, s.entities).m
	save["DeathTime"] = int32(65537)
	s.applyEntitySave(e, save)
	check(1)
	delete(save, "DeathTime")
	s.applyEntitySave(e, save)
	check(0)
}
