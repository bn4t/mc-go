package server

import "testing"

func TestEntityTickSelection(t *testing.T) {
	m := NewManager()
	first := m.Spawn(&Entity{Type: mustEntityType("cow")})
	second := m.Spawn(&Entity{Type: mustEntityType("leash_knot")})
	other := m.Spawn(&Entity{Type: EntityTypePlayer, Dying: true})
	alive := func(e *Entity) bool { return !e.Dying }
	step := m.tickMembers(alive)
	// The current pass keeps its original filter results, even if a
	// callback changes another body's eligibility or spawns a replacement.
	first.Dying = true
	other.Dying = false
	m.Remove(second.ID)
	next := m.Spawn(&Entity{Type: second.Type})
	check := func(got []tickMember, expected ...*Entity) {
		t.Helper()
		want := map[int32]int32{}
		for _, e := range expected {
			want[e.ID] = e.Type
		}
		for _, member := range got {
			if typ, ok := want[member.ID]; !ok || typ != member.Type {
				t.Fatalf("unexpected or duplicate member %+v", member)
			}
			delete(want, member.ID)
		}
		if len(want) > 0 {
			t.Fatalf("missing members %v", want)
		}
	}
	check(step, first, second)
	if _, ok := m.GetPtr(second.ID); ok {
		t.Fatal("retired body remained live")
	}
	check(m.tickMembers(alive), other, next)
	check(m.tickMembers(nil), first, other, next)
}

func BenchmarkEntityTickSelection(b *testing.B) {
	m := NewManager()
	for i := 0; i < 1000; i++ {
		m.Spawn(&Entity{Type: EntityTypePlayer})
	}
	m.Spawn(&Entity{Type: mustEntityType("leash_knot")})
	kind := mustEntityType("leash_knot")
	b.Run("full", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			found := 0
			for _, e := range m.All() {
				if e.Type == kind {
					found++
				}
			}
			if found != 1 {
				b.Fatal(found)
			}
		}
	})
	b.Run("selected", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			found := m.tickMembers(func(e *Entity) bool { return e.Type == kind })
			if len(found) != 1 {
				b.Fatal(len(found))
			}
		}
	})
}
