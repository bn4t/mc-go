package server

import (
	"fmt"
	"testing"
)

func TestRangedArrowSpawn(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		effect     arrowEffect
	}{
		{"stray", "0b01e0dfaefc0fff", arrowEffect{1, 600}},
		{"bogged", "0b01e3c69efc0fff", arrowEffect{18, 100}},
		{"skeleton", "", arrowEffect{}},
	} {
		s := simulationTestServer(t)
		e := &Entity{ID: 141, Type: mustEntityType(tc.name), Dim: dimOverworld, X: 8.5, Y: 136, Z: 11.5, Living: true}
		s.mobShootArrow(e, 8.5, 136, 6.5)
		shots := s.entities.All()
		if len(shots) != 1 {
			t.Fatal(tc.name, len(shots))
		}
		a := shots[0]
		if a.Type != mustEntityType("arrow") || a.arrowShooter != e.ID || a.Data != e.ID || a.X != e.X || a.Y != 137.64000000804663 || a.Z != e.Z {
			t.Fatal(tc.name, a.arrowShooter, a.Data, a.X, a.Y, a.Z)
		}
		if tc.data == "" {
			if len(a.arrowEffects) != 0 {
				t.Fatal(tc.name, a.arrowEffects)
			}
		} else if len(a.arrowEffects) != 1 || a.arrowEffects[0] != tc.effect {
			t.Fatal(tc.name, a.arrowEffects)
		}
		for _, dirty := range []bool{false, false, true} {
			if got := fmt.Sprintf("%x", a.shaftMetadata(dirty)); got != tc.data {
				t.Fatal(tc.name, dirty, got)
			}
		}
		if p := a.shaftMetadata(true); len(p) != 0 {
			t.Fatal(tc.name, "repeat", p)
		}
	}
}

func TestRangedArrowMetadata(t *testing.T) {
	a := Entity{Type: mustEntityType("arrow"), arrowCrit: true, arrowPierce: 3, arrowEffects: []arrowEffect{{1, 600}}}
	check := func(want string) {
		t.Helper()
		if got := fmt.Sprintf("%x", a.shaftMetadata(true)); got != want {
			t.Fatalf("metadata %s, want %s", got, want)
		}
	}
	check("0800010900030b01e0dfaefc0fff")
	a.arrowEffects[0] = arrowEffect{18, 100}
	check("0b01e3c69efc0fff")
	a.arrowEffects[0].dur--
	check("")
	a.arrowEffects = nil
	check("0b01ffffffff0fff")
	check("")
	for _, kind := range []string{"spectral_arrow", "trident"} {
		a = Entity{Type: mustEntityType(kind), arrowEffects: []arrowEffect{{1, 600}}}
		check("")
	}
}
