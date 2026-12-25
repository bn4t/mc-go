package server

import (
	"slices"
	"testing"
)

func TestLivingSummonSeatAdmission(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	s.runSummon("P", []string{"pig", "5.5", "-50", "8.5", `{NoAI:1b,NoGravity:1b,Passengers:[{id:"minecraft:piglin",NoAI:1b,Passengers:[{id:"minecraft:chicken",NoAI:1b}]},{id:"minecraft:hoglin",NoAI:1b}]}`})
	var root *Entity
	for _, copy := range s.entities.All() {
		if copy.Type == mustEntityType("pig") {
			root, _ = s.entities.GetPtr(copy.ID)
		}
	}
	if root == nil || len(root.Passengers) != 2 {
		t.Fatal("missing root or riders")
	}
	child := func(parent *Entity, i int, kind string) *Entity {
		t.Helper()
		if i >= len(parent.Passengers) {
			t.Fatal("missing child", kind)
		}
		e, ok := s.entities.GetPtr(parent.Passengers[i])
		if !ok || e.Type != mustEntityType(kind) || e.Riding != parent.ID || e.X != 5.5 || e.Y != -50 || e.Z != 8.5 || e.WeldedPos != nil {
			t.Fatalf("initial %s seat differs", kind)
		}
		return e
	}
	r := child(root, 0, "piglin")
	leaf := child(r, 0, "chicken")
	other := child(root, 1, "hoglin")
	if len(s.pendingSeatChanges) != 2 {
		t.Fatalf("pending lists %v", s.pendingSeatChanges)
	}
	for _, e := range []*Entity{root, r} {
		if except, ok := s.pendingSeatChanges[e.ID]; !ok || len(except) > 0 {
			t.Fatalf("seat list %d missing or suppressed", e.ID)
		}
	}
	s.flushSeatChanges()
	if len(s.pendingSeatChanges) > 0 || r.Y != -50 || leaf.Y != -50 {
		t.Fatal("flushing attachments moved passengers or left duplicates")
	}
	s.positionMobPassengers(root)
	s.positionMobPassengers(r)
	if r.Y != -49.83125001192093 || other.Y != -49.13125002384186 || leaf.Y <= r.Y || !slices.Equal(root.Passengers, []int32{r.ID, other.ID}) {
		t.Fatalf("seated piglin %g hoglin %g leaf %g, root order %v", r.Y, other.Y, leaf.Y, root.Passengers)
	}
}
