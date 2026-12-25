package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestMobFrostSlots(t *testing.T) {
	leather, ok := world.ItemID("leather_boots")
	if !ok {
		t.Fatal("missing boots")
	}
	for slot := byte(0); slot < 8; slot++ {
		e := &Entity{Living: true}
		e.setMobEquipment(slot, ItemStack{ID: leather, Count: 1})
		protected := slot >= 2 && slot <= 6
		if mobCanFreeze(e, "cow") == protected {
			t.Fatalf("slot %d protection %v", slot, protected)
		}
		e.setMobEquipment(slot, ItemStack{})
		if !mobCanFreeze(e, "cow") {
			t.Fatalf("slot %d stayed protected", slot)
		}
	}
	for _, name := range []string{"skeleton", "stray", "snow_golem", "polar_bear", "wither"} {
		if mobCanFreeze(&Entity{}, name) {
			t.Fatalf("%s can freeze", name)
		}
	}
}

func TestMobFrostClock(t *testing.T) {
	s := simulationTestServer(t)
	s.simulationAction(func() {
		pos := world.Pos{Y: 10}
		powder := world.BlockStateMust("powder_snow")
		s.world.SetBlock(pos, powder)
		s.world.SetBlock(world.Pos{Y: 11}, powder)
		e := s.entities.Spawn(&Entity{Type: mustEntityType("cow"), Dim: dimOverworld, X: .5, Y: 10, Z: .5, Living: true, NoAI: true, NoGravity: true, Health: 10, MaxHealth: 10, TicksFrozen: 138, TickCount: 38, SyncCount: 80})
		frame := func(hp float32, cold int32, inside bool) {
			t.Helper()
			s.mobTickStep()
			s.entityInsideStep()
			if e.Health != hp || e.TicksFrozen != cold || e.IsInPowderSnow != inside {
				t.Fatalf("body %d tracker %d health %g freeze %d inside %v, want %g/%d/%v", e.TickCount, e.SyncCount, e.Health, e.TicksFrozen, e.IsInPowderSnow, hp, cold, inside)
			}
		}
		frame(10, 139, true)
		e.SyncCount = 93
		frame(9, 140, true)
		s.world.SetBlock(pos, world.Air)
		s.world.SetBlock(world.Pos{Y: 11}, world.Air)
		frame(9, 138, false)
		e.Dormant = true
		frame(9, 138, false)
	})
}

func TestMobFrostPassengerReload(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	s.runSummon("P", []string{"pig", "1", "2", "1", `{NoAI:1b,NoGravity:1b,Passengers:[{id:"minecraft:cow",NoAI:1b,TicksFrozen:213.75f}]}`})
	check := func(s *Server) {
		t.Helper()
		count := 0
		for _, e := range s.entities.All() {
			if e.Type != mustEntityType("cow") {
				continue
			}
			if e.Riding == 0 || e.TicksFrozen != 213 || e.ExtraNBT["TicksFrozen"] != nil {
				t.Fatalf("riding %d count %d extras %v", e.Riding, e.TicksFrozen, e.ExtraNBT)
			}
			count++
		}
		if count != 1 {
			t.Fatalf("got %d cows", count)
		}
	}
	check(s)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	cold := nativeSaveTestServer(t)
	cold.WorldDir = s.WorldDir
	if err := cold.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	check(cold)
}
