package server

import (
	"math"
	"testing"

	"mc-go/internal/world"
)

func TestStandStrikeWindow(t *testing.T) {
	s := simulationTestServer(t)
	for i, delay := range []int64{0, 1, 5, 6, 10} {
		now := int64(20 + i*20)
		s.setGameTimeBase(now)
		e := s.entities.Spawn(&Entity{Type: mustEntityType("armor_stand"), Living: true, Dim: dimOverworld, Y: 12, Health: 20, HurtTime: 4})
		copy, ok := s.entities.Get(e.ID)
		if !ok {
			t.Fatal("stand missing")
		}
		check := func(source string, success, removed bool) {
			t.Helper()
			hit := s.applyMobHit(&copy, 0, source, nil, nil)
			_, exists := s.entities.Get(e.ID)
			if hit.accepted != success || hit.graced == success || hit.died != removed || exists == removed || hit.dealt != 0 || e.Dying || e.Health != 20 || e.HurtTime != 4 || e.invulnTicks != 0 {
				t.Fatalf("delay %d %s hit=%+v exists=%t hp=%g hurt=%d", delay, source, hit, exists, e.Health, e.HurtTime)
			}
		}
		check("spear", true, false)
		if e.standLastHit != s.gameTime() {
			t.Fatalf("strike time %d", e.standLastHit)
		}
		s.setGameTimeBase(now + delay)
		check("mob_projectile", false, false)
		check("mace_smash", true, delay <= 5)
		if delay > 5 {
			check("player_attack", true, true)
		}
		// The old snapshot points to a removed entity.
		if hit := s.applyMobHit(&copy, 0, "arrow", nil, nil); hit != (mobHurtResult{graced: true}) {
			t.Fatalf("stale stand %+v", hit)
		}
		if _, present := s.entities.Get(e.ID); present {
			t.Fatal("stand reappeared")
		}
	}
}

func TestStandDropLayers(t *testing.T) {
	s := simulationTestServer(t)
	gear, _ := world.ItemID("leather_helmet")
	stand, _ := world.ItemID("armor_stand")
	for _, kind := range []string{"arrow", "player_explosion", "generic_kill"} {
		e := s.entities.Spawn(&Entity{Type: mustEntityType("armor_stand"), Dim: dimOverworld, Living: true, Health: 20, X: -.1, Y: 11.875, Z: -5.2, CustomName: "Chime", Equips: map[int32]ItemStack{equipHelmet: {ID: gear, Count: 1}}})
		hit := s.applyMobHit(e, 0, kind, nil, nil)
		if !hit.died || hit.accepted != (kind == "arrow") || hit.dealt != 0 || e.Dying {
			t.Fatalf("%s %+v", kind, hit)
		}
		want := map[int32]float64{}
		if kind == "arrow" {
			want[stand] = 11.375
		}
		if kind != "generic_kill" {
			want[gear] = 12.375
		}
		for _, drop := range s.entities.All() {
			if drop.Type != mustEntityType("item") {
				t.Fatalf("unexpected type %d", drop.Type)
			}
			y, ok := want[drop.Item.ID]
			if !ok || drop.Item.Count != 1 || drop.PickupDelay != 10 || drop.MotionY != .2 || math.Abs(drop.X+.5) > .25 || math.Abs(drop.Y-y) > .25 || math.Abs(drop.Z+5.5) > .25 || len(drop.dataSync) == 0 {
				t.Fatalf("%s stack=%+v x=%g y=%g z=%g", kind, drop.Item, drop.X, drop.Y, drop.Z)
			}
			if (drop.Item.ID == stand) != (drop.Item.Name == "Chime") {
				t.Fatalf("drop name %q", drop.Item.Name)
			}
			delete(want, drop.Item.ID)
			s.entities.Remove(drop.ID)
		}
		if len(want) != 0 {
			t.Fatalf("%s missing drops %v", kind, want)
		}
	}
}
