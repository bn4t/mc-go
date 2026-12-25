package server

import (
	"slices"
	"testing"
)

func TestConversionSeatReplacement(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	add := func(kind string) *Entity {
		e, ok := s.summonMobRaw(s.dims[dimOverworld], kind, 5.5, -50, 8.5, false, false)
		if !ok {
			t.Fatal(kind)
		}
		return e
	}
	board := func(parent *Entity, kind string) *Entity {
		e := add(kind)
		parent.Passengers = append(parent.Passengers, e.ID)
		e.Riding = parent.ID
		return e
	}
	mount := add("pig")
	mount.NoAI = true
	mount.NoGravity = true
	immune := board(mount, "piglin_brute")
	immune.TimeInOverworld = 268
	immune.ImmuneToZombification = true
	immune.NoAI = true
	s.mobTickStep()
	if immune.TimeInOverworld != 268 {
		t.Fatal("inactive clock changed")
	}
	immune.NoAI = false
	s.mobTickStep()
	if immune.TimeInOverworld != 0 {
		t.Fatal("active immune clock retained")
	}
	immune.TimeInOverworld = 299
	immune.ImmuneToZombification = false
	s.mobTickStep()
	if immune.TimeInOverworld != 300 || immune.Riding != mount.ID {
		t.Fatal("early conversion")
	}
	s.mobTickStep()
	if _, ok := s.entities.GetPtr(immune.ID); ok || immune.Riding != 0 || len(mount.Passengers) != 1 {
		t.Fatal("old rider remained")
	}
	replacement, ok := s.entities.GetPtr(mount.Passengers[0])
	if !ok || replacement.Type != mustEntityType("zombified_piglin") || replacement.Riding != mount.ID || replacement.TickCount != 0 || replacement.Y != immune.Y {
		t.Fatal("lost or prematurely ticked rider")
	}
	if _, ok := s.pendingSeatChanges[mount.ID]; !ok {
		t.Fatal("missing seat update")
	}
}
func TestConversionSeatCapacity(t *testing.T) {
	s := nativeSaveTestServer(t)
	add := func(kind string, parent *Entity) *Entity {
		e := s.entities.Spawn(&Entity{Living: true, Type: mustEntityType(kind), Dim: dimOverworld, Health: 10, X: 4, Y: 10, Z: 7})
		if parent != nil {
			e.Riding = parent.ID
			parent.Passengers = append(parent.Passengers, e.ID)
		}
		return e
	}
	parent := add("pig", nil)
	a := add("cow", parent)
	b := add("hoglin", parent)
	c := add("sheep", parent)
	first := add("chicken", b)
	extra := add("piglin", b)
	extra.Y = 11
	newBody := s.mobConvert(b, "zoglin", mobConversion{keepEquipment: true})
	if newBody == nil || newBody.Riding != 0 || !slices.Equal(parent.Passengers, []int32{a.ID, c.ID}) {
		t.Fatal("replacement displaced a sibling")
	}
	if !slices.Equal(newBody.Passengers, []int32{first.ID}) || first.Riding != newBody.ID || first.BoardingCooldown != 0 || first.Y != 10+float64(float32(1.4)) {
		t.Fatal("first passenger transfer")
	}
	if extra.Riding != 0 || extra.Y != 11 || extra.BoardingCooldown != 60 || len(b.Passengers) != 0 {
		t.Fatal("unreleased passenger")
	}
	if len(s.pendingSeatChanges) != 2 {
		t.Fatalf("missing list updates %v", s.pendingSeatChanges)
	}
}
