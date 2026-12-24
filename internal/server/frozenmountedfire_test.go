package server

import "testing"

func TestLivingFireNativeContinuity(t *testing.T) {
	s := nativeSaveTestServer(t)
	pig, ok := s.summonMobRawSpawn(s.dims[dimOverworld], "pig", 8.5, 8, 9.5, false, false)
	if !ok {
		t.Fatal("pig summon failed")
	}
	uuid := pig.UUID
	save := entitySaveMap(pig, s.clock.count, s.entities).m
	save["NoAI"], save["NoGravity"], save["Silent"] = int8(1), int8(1), int8(1)
	save["Fire"], save["HurtTime"] = int32(65577), float64(3.75)
	s.applyEntitySave(pig, save)
	check := func(fire, hurt int16, hp float32) {
		t.Helper()
		row := entitySaveMap(pig, s.clock.count, s.entities).m
		if pig.FireTicks != int32(fire) || pig.HurtTime != hurt || pig.Health != hp || row["Fire"] != fire || row["HurtTime"] != hurt {
			t.Fatalf("fire/hurt/health %d/%d/%g saved %v/%v, want %d/%d/%g", pig.FireTicks, pig.HurtTime, pig.Health, row["Fire"], row["HurtTime"], fire, hurt, hp)
		}
	}
	check(41, 3, 10)
	s.mobTickStep()
	check(40, 2, 10)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	loaded := nativeSaveTestServer(t)
	loaded.WorldDir = s.WorldDir
	if err := loaded.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	s = loaded
	pig = tagBodyByUUID(t, s, uuid)
	check(40, 2, 10)
	s.mobTickStep()
	check(39, 9, 9)
	save = entitySaveMap(pig, s.clock.count, s.entities).m
	delete(save, "Fire")
	save["HurtTime"] = "bad"
	s.applyEntitySave(pig, save)
	check(0, 0, 9)
}

func TestFrozenMountedFireFrame(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	animal := func(fire int32) *Entity {
		return s.entities.Spawn(&Entity{
			Type: mustEntityType("camel"), Dim: dimOverworld, Living: true, Y: 162,
			NoAI: true, NoGravity: true, Silent: true, Age: 1000, FireTicks: fire,
			// A nonzero DeathTime suppresses random healing without
			// changing this healthy camel's fire and hurt clocks.
			Health: 32, AirSupply: 300, deathTicks: 1,
		})
	}
	root, child, sibling, free := animal(41), animal(40), animal(1), animal(40)
	root.Invulnerable = true
	root.Passengers = []int32{child.ID, sibling.ID}
	child.Riding, sibling.Riding = root.ID, root.ID
	frozenScalePlayer(t, s, "FireA", child)
	frozenScalePlayer(t, s, "FireB", child)
	s.SetFrozen(true)

	check := func(step int, e *Entity, fire int32, hp float32, hurt int16) {
		t.Helper()
		if e.FireTicks != fire || e.Health != hp || e.HurtTime != hurt {
			t.Fatalf("frame %d entity %d: fire=%d hp=%g hurt=%d, want %d %g %d",
				step, e.ID, e.FireTicks, e.Health, e.HurtTime, fire, hp, hurt)
		}
	}
	// A world tick can run first. Only the unattached animal should burn.
	s.mobTickStep()
	check(0, root, 41, 32, 0)
	check(0, child, 40, 32, 0)
	check(0, sibling, 1, 32, 0)
	check(0, free, 39, 31, 9)
	for i := 1; i <= 40; i++ {
		s.frozenMountedScaleCallbacksOwned()
		check(i, root, int32(41-i), 32, 0)
		check(i, sibling, 0, 32, 0)
		hp := float32(31 - (i-1)/20)
		hurt := int16(max(0, 9-(i-1)%20))
		check(i, child, int32(40-i), hp, hurt)
		if i == 1 || i == 21 {
			s.mobTickStep()
			check(i, root, int32(41-i), 32, 0)
			check(i, child, int32(40-i), hp, hurt)
		}
	}
	check(40, free, 37, 31, 7)
	// Severing the reciprocal link removes the non-player root from
	// the graph. The owner callback and the next world step must agree.
	root.Passengers = nil
	s.frozenMountedScaleCallbacksOwned()
	check(41, root, 1, 32, 0)
	s.mobTickStep()
	check(41, root, 0, 32, 0)
}
