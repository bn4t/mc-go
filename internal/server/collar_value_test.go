package server

import (
	"testing"

	"mc-go/internal/nbt"
)

func TestCollarColorCodec(t *testing.T) {
	for _, kind := range []string{"cat", "wolf"} {
		e := &Entity{Living: true, Type: mustEntityType(kind)}
		for _, tc := range []struct {
			input   any
			color   int32
			changed bool
		}{
			{nil, 14, false}, {int8(0), 0, true}, {int32(16), 0, false}, {int8(-1), 0, false},
			{int16(15), 15, true}, {int64(3), 3, true}, {float32(3.99), 3, false}, {float64(2.8), 2, true},
			{"5", 14, true}, {nbt.List{}, 14, false}, {int32(5), 5, true}, {nil, 14, true},
		} {
			e.MetaDirty = false
			e.loadCollar(tc.input)
			if got := collarColorValue(e); got != tc.color || e.MetaDirty != tc.changed {
				t.Fatalf("%s input %#v got %d dirty %t", kind, tc.input, got, e.MetaDirty)
			}
			if got := entitySaveMap(e, 0, nil).m["CollarColor"]; got != int8(tc.color) {
				t.Fatalf("saved %s %#v", kind, got)
			}
		}
	}
}

func TestNativeRiderCollarReload(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	first := s.entities.nextID.Load()
	s.runSummon("P", []string{"oak_boat", "7", "-59", "8", `{Passengers:[{id:cat,NoAI:1b,Tags:[Pet],CollarColor:3b},{id:wolf,NoAI:1b,Tags:[Hound],CollarColor:0b}]}`})
	boat, ok := s.entities.GetPtr(first)
	if !ok || len(boat.Passengers) != 2 {
		t.Fatal("missing passengers")
	}
	source := entitySaveMap(boat, 0, s.entities).m
	target := nativeSaveTestServer(t)
	restored := target.restoreVehicleNative(target.dims[dimOverworld], "oak_boat", source, [3]float64{7.5, -59, 8.5}, boat.UUID)
	if restored == nil || len(restored.Passengers) != 2 {
		t.Fatal("missing restored boat or riders")
	}
	for i, tag := range []string{"Pet", "Hound"} {
		id := restored.Passengers[i]
		e, ok := target.entities.GetPtr(id)
		if !ok || e.Riding != restored.ID || collarColorValue(e) != []int32{3, 0}[i] {
			t.Fatalf("lost collar on %s", tag)
		}
		save := entitySaveMap(e, 0, target.entities).m
		save["CollarColor"] = int8(10)
		target.applyEntitySave(e, save)
		if got := collarColorValue(e); got != 10 {
			t.Fatalf("updated %s to %d", tag, got)
		}
		delete(save, "CollarColor")
		target.applyEntitySave(e, save)
		if got := collarColorValue(e); got != 14 {
			t.Fatalf("reset %s to %d", tag, got)
		}
	}
}
