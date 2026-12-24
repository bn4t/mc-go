package server

import (
	"math"
	"testing"

	"mc-go/internal/world"
)

func TestStandFireSurvival(t *testing.T) {
	s := simulationTestServer(t)
	e := s.entities.Spawn(&Entity{Type: mustEntityType("armor_stand"), Living: true, Dim: dimOverworld, Y: 10, Health: 20, HurtTime: 3, NoGravity: true, FireTicks: 40})
	// This path must also work for callbacks passing a copied entity.
	snapshot, ok := s.entities.Get(e.ID)
	if !ok {
		t.Fatal("missing stand")
	}
	for _, kind := range []string{"on_fire", "on_fire"} {
		dealt, graced, removed := s.damageMob(&snapshot, 1.25, kind, nil, &damageInfo{typeName: kind})
		if dealt != 0 || !graced || removed {
			t.Fatalf("%s result %v %t %t", kind, dealt, graced, removed)
		}
	}
	if e.Health != 12 || e.HurtTime != 3 || e.invulnTicks != 0 || e.FireTicks != 40 || !e.MetaDirty {
		t.Fatalf("two burn hits hp=%g hurt=%d invulnerability=%d fire=%d dirty=%t", e.Health, e.HurtTime, e.invulnTicks, e.FireTicks, e.MetaDirty)
	}
	e.FireTicks = 0
	s.damageMob(&snapshot, 8, "campfire", nil, nil)
	if e.FireTicks != 100 || e.Health != 12 {
		t.Fatalf("ignition %d / %g", e.FireTicks, e.Health)
	}
	s.damageMob(&snapshot, 0, "in_fire", nil, nil)
	if e.FireTicks != 100 || e.Health != float32(12)-float32(.15) {
		t.Fatalf("contact %d / %g", e.FireTicks, e.Health)
	}
	for _, tc := range []string{"invisible", "marker", "invulnerable"} {
		e.setStandInvisible(tc == "invisible")
		e.ArmorStandMarker = tc == "marker"
		e.Invulnerable = tc == "invulnerable"
		e.FireTicks = 20
		before := e.Health
		if s.mobBurnFrame(e, "armor_stand") || e.Health != before || e.FireTicks != 19 || e.livingFlags&1 == 0 {
			t.Fatalf("%s hp=%g fire=%d flags=%x", tc, e.Health, e.FireTicks, e.livingFlags)
		}
	}
}

func TestStandVisibilitySave(t *testing.T) {
	s := simulationTestServer(t)
	e := s.entities.Spawn(&Entity{Type: mustEntityType("armor_stand"), Living: true, Dim: dimOverworld, Y: 10, Health: 20, FireTicks: 20, livingFlags: 0x41})
	for _, tc := range []int8{1, 0, 1, 0} {
		save := entitySaveMap(e, 0, s.entities).m
		if tc == 1 {
			save["Invisible"] = tc
		} else {
			delete(save, "Invisible")
		}
		s.applyEntitySave(e, save)
		row := entitySaveMap(e, 0, s.entities).m
		if row["Invisible"] != tc || e.livingFlags != 0x41|byte(tc)<<5 {
			t.Fatalf("Invisible=%#v flags=%x want %d", row["Invisible"], e.livingFlags, tc)
		}
		if _, stale := e.ExtraNBT["Invisible"]; stale {
			t.Fatal("duplicate visibility tag")
		}
	}
}

func TestStandFireBreakThreshold(t *testing.T) {
	s := simulationTestServer(t)
	stick, ok := world.ItemID("stick")
	if !ok {
		t.Fatal("missing stick")
	}
	for _, hp := range []float32{math.Nextafter32(4.5, 5), 4.5, 4, 1} {
		e := s.entities.Spawn(&Entity{Type: mustEntityType("armor_stand"), Dim: dimOverworld, X: -1.25, Y: 10.25, Z: -2.75, Living: true, FireTicks: 20, Health: hp, Silent: true, Equips: map[int32]ItemStack{equipMainHand: {ID: stick, Count: 3}}})
		before := len(s.entities.All())
		gone := s.mobBurnFrame(e, "armor_stand")
		_, present := s.entities.Get(e.ID)
		if gone != (hp <= 4.5) || present == gone || e.Dying {
			t.Fatalf("start %g gone %t present %t dying %t", hp, gone, present, e.Dying)
		}
		if !gone && e.Health != hp-4 {
			t.Fatalf("surviving hp %g", e.Health)
		}
		if gone && len(s.entities.All()) != before {
			t.Fatal("expected equipment to replace removed body")
		}
	}
	n := 0
	for _, e := range s.entities.All() {
		if e.Type == mustEntityType("item") {
			n++
			if e.PickupDelay != 10 || e.Item.ID != stick || e.Item.Count != 3 || e.MotionY != .2 || math.Abs(e.X+1.5) > .25 || math.Abs(e.Y-11.375) > .25 || math.Abs(e.Z+2.5) > .25 {
				t.Fatalf("loot %+v pos %g %g %g", e.Item, e.X, e.Y, e.Z)
			}
		}
	}
	if n != 3 {
		t.Fatalf("items %d", n)
	}
}
