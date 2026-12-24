package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestMobNoGravityHoldAndRelease(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	for i, ticks := range []int{0, 1, 2, 5, 13} {
		e, ok := s.summonMobRawSpawn(d, "zombie", float64(i)*4+.5, -47, .5, false, false)
		if !ok {
			t.Fatal("zombie summon failed")
		}
		e.setNoGravity(true)
		for j := 0; j < ticks; j++ {
			s.mobMoveStep(e, d.w)
			if e.Y != -47 || e.MotionY != 0 || e.FallDist != 0 || e.Grounded {
				t.Fatalf("held tick %d: y=%g dy=%g distance=%g ground=%t", j+1, e.Y, e.MotionY, e.FallDist, e.Grounded)
			}
		}
		e.setNoGravity(false)
		for j := 0; j < 34 && !e.Grounded; j++ {
			s.mobMoveStep(e, d.w)
		}
		if e.Y != -60 || !e.Grounded || e.FallDist != 0 || e.Health != 10 {
			t.Fatalf("after %d held ticks: y=%g ground=%t distance=%g health=%g", ticks, e.Y, e.Grounded, e.FallDist, e.Health)
		}
	}
}

// A saved body must resume its existing trajectory, including the
// current velocity and the partial distance from earlier ticks.
func TestMobFallNativeContinuity(t *testing.T) {
	s := nativeSaveTestServer(t)
	s.world.SetBlock(world.Pos{X: 8, Y: -1, Z: 9}, world.Stone)
	pig, ok := s.summonMobRawSpawn(s.dims[dimOverworld], "pig", 8.5, 8, 9.5, false, false)
	if !ok {
		t.Fatal("pig summon failed")
	}
	uuid := pig.UUID
	reload := func() {
		t.Helper()
		if err := s.SaveWorld(); err != nil {
			t.Fatal(err)
		}
		next := nativeSaveTestServer(t)
		next.WorldDir = s.WorldDir
		if err := next.LoadWorld(); err != nil {
			t.Fatal(err)
		}
		s = next
		pig = tagBodyByUUID(t, s, uuid)
	}
	check := func(y, dy, dist float64, ground bool, hp float32) {
		t.Helper()
		row := entitySaveMap(pig, s.clock.count, s.entities).m
		if pig.Y != y || pig.MotionY != dy || pig.FallDist != dist || pig.Grounded != ground || pig.Health != hp || row["fall_distance"] != dist || row["OnGround"] != nbtBool(ground) {
			t.Fatalf("pig y=%g dy=%g dist=%g onGround=%t hp=%g saved %v/%v, want %g %g %g %t %g", pig.Y, pig.MotionY, pig.FallDist, pig.Grounded, pig.Health, row["fall_distance"], row["OnGround"], y, dy, dist, ground, hp)
		}
	}
	for range 13 {
		s.mobMoveStep(pig, s.dims[dimOverworld].w)
	}
	check(2.311611207172609, -.9054323524772837, 5.688388764858246, false, 10)
	reload()
	check(2.311611207172609, -.9054323524772837, 5.688388764858246, false, 10)
	s.mobMoveStep(pig, s.dims[dimOverworld].w)
	check(1.4061788546953253, -.9657237242233685, 6.593821108341217, false, 10)
	reload()
	check(1.4061788546953253, -.9657237242233685, 6.593821108341217, false, 10)
	for range 2 {
		s.mobMoveStep(pig, s.dims[dimOverworld].w)
	}
	check(0, -.0784000015258789, 0, true, 5)
	reload()
	check(0, -.0784000015258789, 0, true, 5)
	s.mobMoveStep(pig, s.dims[dimOverworld].w)
	check(0, -.0784000015258789, 0, true, 5)
}

func TestLlamaAttackLandingAndHurtTime(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	llama, ok := s.summonMobRawSpawn(d, "trader_llama", 2.5, -59.875, .5, false, false)
	if !ok {
		t.Fatal("trader llama summon failed")
	}
	target, ok := s.summonMobRawSpawn(d, "zombie", 8.5, -60, .5, false, false)
	if !ok {
		t.Fatal("zombie summon failed")
	}
	llama.Health, llama.MotionY, llama.FallDist = 1, -1, 7.875
	if !s.llamaHunterStep(llama, d.w) || llama.LlamaSpitMob != target.ID {
		t.Fatal("trader llama did not acquire the target")
	}
	if !llama.Grounded || llama.Y != -60 || llama.Health != 0 || !llama.Dying || llama.FallDist != 0 {
		t.Fatalf("after impact y=%g ground=%t hp=%g dying=%t distance=%g", llama.Y, llama.Grounded, llama.Health, llama.Dying, llama.FallDist)
	}
	for age := 0; age < 20; age++ {
		row := entitySaveMap(llama, s.clock.count, s.entities).m
		if row["DeathTime"] != int16(age) || row["HurtTime"] != int16(max(0, 10-age)) {
			t.Fatalf("corpse age %d: death=%v hurt=%v", age, row["DeathTime"], row["HurtTime"])
		}
		if s.entities.TickDeath(llama.ID) != (age == 19) {
			t.Fatalf("unexpected removal decision at age %d", age+1)
		}
	}
}
