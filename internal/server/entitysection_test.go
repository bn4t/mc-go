package server

import (
	"slices"
	"testing"
)

func TestBlastQuerySectionOrder(t *testing.T) {
	m := NewManager()
	// In increasing query order. Sections starting at -16 on Z and Y
	// follow their positive neighbors in the packed field.
	var want []*Entity
	for _, p := range [][3]float64{
		{-16.1, 5, 0}, {-0.1, 7, 0}, {0, 0, 0}, {0, 16, 0}, {0, -0.1, 0},
		{0, 0, 16}, {0, 0, -0.1}, {16, 0, 0},
	} {
		want = append(want, m.Spawn(&Entity{Type: mustEntityType("zombie"), X: p[0], Y: p[1], Z: p[2], Living: true}))
	}
	got := slices.Clone(want)
	slices.Reverse(got)
	orderBlastVictims(got)
	for i, e := range got {
		if e != want[i] {
			t.Fatalf("position %d got mob %d want %d", i, e.ID, want[i].ID)
		}
	}
}

func TestBlastQueryReturnOrder(t *testing.T) {
	m := NewManager()
	a := m.Spawn(&Entity{Type: mustEntityType("zombie"), Living: true})
	b := m.Spawn(&Entity{Type: mustEntityType("skeleton"), Living: true})
	check := func(x float64, want *Entity) {
		t.Helper()
		if !m.Update(a.ID, x, 0, 0, 0, 0, false) {
			t.Fatal("lost mob")
		}
		got := []*Entity{b, a}
		orderBlastVictims(got)
		if got[0] != want {
			t.Fatalf("after moving to %g first mob %d want %d", x, got[0].ID, want.ID)
		}
	}
	check(15.99, a)
	check(16, b)
	check(0, b)
	check(1, b)
}
