package server

import (
	"reflect"
	"testing"
)

func TestMountOwnerReload(t *testing.T) {
	s := nativeSaveTestServer(t)
	s.SetFrozen(true)
	for kind := range mountScreenTypes {
		t.Run(kind, func(t *testing.T) {
			e, ok := s.summonMob(s.dims[dimOverworld], kind, 1.5, 0, 1.5, true)
			if !ok {
				t.Fatal("summon failed")
			}
			save := func() map[string]any { return entitySaveMap(e, s.clock.count, s.entities).m }
			check := func(tame bool, value any, want []int32) {
				t.Helper()
				data := save()
				if value == nil {
					delete(data, "Owner")
				} else {
					data["Owner"] = value
				}
				data["Tame"] = nbtBool(tame)
				s.applyEntitySave(e, data)
				saved := save()
				got, exists := saved["Owner"]
				if e.Tamed != tame || exists != e.mountOwnerSet || exists != (want != nil) || exists && !reflect.DeepEqual(got, want) {
					t.Fatalf("Owner %#v with Tame=%t gave %#v set=%t Tame=%t, want %v", value, tame, got, e.mountOwnerSet, e.Tamed, want)
				}
				if !exists && (e.ownerUUID != ([16]byte{}) || e.owner != "") {
					t.Fatal("owner retained after removal")
				}
				if _, extra := e.ExtraNBT["Owner"]; extra {
					t.Fatal("saved owner duplicated in extras")
				}
			}
			id := []int32{1, -2, 3, -4}
			check(false, id, id)
			check(true, nil, nil)
			check(false, "00000001-ffff-fffe-0000-0003fffffffc", id)
			check(false, []int32{0, 0, 0, 0}, []int32{0, 0, 0, 0})
			check(true, []int32{1, 2, 3}, nil)
			check(true, id, id)
			check(true, nil, nil)
		})
	}
}

func TestOwnerRelationSource(t *testing.T) {
	s := simulationTestServer(t)
	player := entityViewer(t, s, 776, "PetOwner")
	player.active.Store(true)
	child := s.entities.Spawn(&Entity{Type: mustEntityType("wolf"), Living: true, Dim: dimOverworld})
	check := func(id int32) {
		t.Helper()
		got := s.executeRelated(&dataEntity{mob: child}, "owner")
		if id == 0 && len(got) == 0 {
			return
		}
		if len(got) != 1 || entityIDOf(got[0]) != id || id == 0 {
			t.Fatalf("owner got %v, want entity %d", got, id)
		}
	}
	s.assignTamableOwner(child, player.getUUID(), true)
	check(player.entityID.Load())
	if child.owner != player.getName() {
		t.Fatal("player name missing")
	}
	uid := [16]byte{8, 7, 6, 5}
	s.assignTamableOwner(child, uid, true)
	if child.owner != "" {
		t.Fatal("former player retained")
	}
	check(0)
	other := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld, UUID: uid})
	check(0)
	s.entities.Remove(other.ID)
	leader := s.entities.Spawn(&Entity{Type: mustEntityType("cow"), Living: true, Health: 0, Dim: dimNether, UUID: uid})
	check(leader.ID)
	leader.Dormant = true
	check(0)
	leader.Dormant = false
	check(leader.ID)
	s.entities.Remove(leader.ID)
	check(0)
	leader = s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Living: true, Health: 10, Dim: dimOverworld, UUID: uid})
	check(leader.ID)
	s.assignTamableOwner(child, [16]byte{}, false)
	check(0)
}
