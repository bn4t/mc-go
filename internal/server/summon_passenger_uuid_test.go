package server

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
)

func TestSummonSeatCollisionAdmission(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	busy := [16]byte{15: 8}
	used := s.entities.Spawn(&Entity{Type: mustEntityType("cow"), Dim: dimOverworld, UUID: busy, Living: true})
	id := s.entities.nextID.Load()
	before := len(s.entities.Live())
	for i, v := range []struct{ kind, nbt string }{
		{"minecart", `{UUID:[I;0,0,0,1],Passengers:[{id:pig,UUID:[I;0,0,0,2]},{id:cow,UUID:[I;0,0,0,8]}]}`},
		{"pig", `{UUID:[I;0,0,0,3],Passengers:[{id:cow,UUID:[I;0,0,0,8]}]}`},
		{"oak_boat", `{UUID:[I;0,0,0,4],Passengers:[{id:"minecraft:horse",UUID:[I;0,0,0,5],Passengers:[{id:pig,UUID:[I;0,0,0,8]}]}]}`},
	} {
		s.runSummon("P", []string{v.kind, "7", "-59", "8", v.nbt})
		id += []int32{3, 2, 3}[i]
		if n := len(s.entities.Live()); n != before || len(s.pendingSeatChanges) != 0 || s.entities.nextID.Load() != id {
			t.Fatalf("partial admission after %s, %d world records, next ID %d and seats %v", v.nbt, n, s.entities.nextID.Load(), s.pendingSeatChanges)
		}
	}
	if !s.entities.Remove(used.ID) {
		t.Fatal("lost original cow")
	}
	s.runSummon("P", []string{"minecart", "7", "-59", "8", `{UUID:[I;0,0,0,1],Passengers:[{id:pig,UUID:[I;0,0,0,2]},{id:cow,UUID:[I;0,0,0,8]}]}`})
	root, ok := s.entities.GetPtr(id)
	if !ok || len(root.Passengers) != 2 {
		t.Fatal("missing cart or riders after release")
	}
	if _, raw := root.ExtraNBT["Passengers"]; raw {
		t.Fatal("raw passenger list remained on the vehicle")
	}
	for i, key := range []byte{2, 8} {
		p, ok := s.entities.GetPtr(root.Passengers[i])
		if !ok || p.UUID != ([16]byte{15: key}) || p.Riding != root.ID {
			t.Fatalf("bad passenger %d", i)
		}
	}
}

func TestDuplicateSeatReference(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	first := s.entities.nextID.Load()
	s.runSummon("P", []string{"oak_boat", "7", "-59", "8", `{UUID:[I;1,2,3,4],Passengers:[{id:cow,Tags:[A],UUID:[I;1,2,3,4]},{id:pig,Tags:[B],UUID:[I;1,2,3,5]}]}`})
	root, ok := s.entities.GetPtr(first)
	if !ok || len(root.Passengers) != 2 {
		t.Fatal("expected two riders")
	}
	unlisted := root.Passengers[0]
	if _, ok := s.entities.GetPtr(unlisted); ok {
		t.Fatal("duplicate joined the world")
	}
	children := s.executeRelated(&dataEntity{mob: root}, "passengers")
	if len(children) != 2 || children[0].mob.UUID != root.UUID || children[0].mob.ID != unlisted || children[1].mob.ID != root.Passengers[1] {
		t.Fatal("lost passenger order")
	}
	parents := s.executeRelated(children[0], "vehicle")
	if len(parents) != 1 || parents[0].mob != root {
		t.Fatal("lost parent")
	}
	if ctrl := s.executeRelated(&dataEntity{mob: root}, "controller"); len(ctrl) != 1 || ctrl[0].mob != children[0].mob {
		t.Fatal("first rider not in control")
	}
	saved := entitySaveMap(root, s.clock.count, s.entities).m
	list, ok := saved["Passengers"].(nbt.List)
	if !ok || len(list.Items) != 2 {
		t.Fatal("lost saved passenger")
	}
	for i, r := range children {
		v := list.Items[i].(map[string]any)
		if !reflect.DeepEqual(v["UUID"], uuidInts(r.mob.UUID)) {
			t.Fatalf("saved UUID %v, want %v", v["UUID"], uuidInts(r.mob.UUID))
		}
	}
	s.runRideDismount(children[0])
	if len(root.unlistedPassengers) != 0 || len(root.Passengers) != 1 || root.Passengers[0] != children[1].mob.ID {
		t.Fatal("unlisted seat leaked after dismount")
	}
	if out := s.executeRelated(children[0], "vehicle"); len(out) != 0 {
		t.Fatal("stale vehicle lookup")
	}
}
