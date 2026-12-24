package server

import (
	"bytes"
	"reflect"
	"testing"

	"mc-go/internal/protocol"
)

func TestMountMenuAdmission(t *testing.T) {
	for _, tc := range []struct {
		kind                    string
		tamed, horseTamed, baby bool
		side, seat              bool
	}{
		{"horse", false, true, false, true, true},
		{"horse", true, false, false, false, false},
		{"donkey", false, true, true, false, true},
		{"camel", false, false, false, true, true},
		{"camel_husk", false, false, false, true, true},
		{"nautilus", true, false, false, true, true},
		{"nautilus", false, true, false, false, false},
		{"nautilus", true, false, true, false, true},
		{"zombie_nautilus", true, false, false, true, true},
		{"zombie_nautilus", false, true, false, false, false},
		{"wolf", true, true, false, false, false},
		{"pig", false, true, false, false, false},
	} {
		e := Entity{Type: mustEntityType(tc.kind), tamed: tc.tamed, Tamed: tc.horseTamed, Baby: tc.baby}
		if mountCanOpen(&e, false) != tc.side || mountCanOpen(&e, true) != tc.seat {
			t.Errorf("wrong admission for %+v", tc)
		}
	}
}

func TestTamableOwnerReplacement(t *testing.T) {
	s := nativeSaveTestServer(t)
	s.SetFrozen(true)
	for _, kind := range []string{"nautilus", "zombie_nautilus", "cat", "wolf", "parrot"} {
		t.Run(kind, func(t *testing.T) {
			e, ok := s.summonMob(s.dims[dimOverworld], kind, 1.5, 0, 1.5, true)
			if !ok {
				t.Fatal("summon failed")
			}
			save := func() map[string]any { return entitySaveMap(e, s.clock.count, s.entities).m }
			check := func(owner []int32, sit bool, expected []byte) {
				t.Helper()
				data := save()
				last := snapLivingMeta(e)
				if owner == nil {
					delete(data, "Owner")
				} else {
					data["Owner"] = owner
				}
				if sit {
					data["Sitting"] = int8(1)
				} else {
					delete(data, "Sitting")
				}
				e.MetaDirty = false
				s.applyEntitySave(e, data)
				var b protocol.Buffer
				tamableMetaEmit(&b, e, &last)
				if !bytes.Equal(b.Bytes(), expected) || len(expected) > 0 && !e.MetaDirty {
					t.Fatalf("owner %v sit %t metadata %x dirty %v, want %x", owner, sit, b.Bytes(), e.MetaDirty, expected)
				}
				out := save()
				v, has := out["Owner"]
				if has != (owner != nil) || has && !reflect.DeepEqual(v, owner) || e.tamed != has || out["Sitting"] != nbtBool(sit) || e.Sitting != sit || e.SittingPose != sit {
					t.Fatalf("Owner=%#v tame=%t sit=%#v pose=%t, want %v sit=%t", v, e.tamed, out["Sitting"], e.SittingPose, owner, sit)
				}
			}
			first := []int32{1, 2, 3, 4}
			second := []int32{5, 6, 7, 8}
			check(first, true, []byte{18, 0, 5, 19, 13, 1, 0, 0, 0, 1, 0, 0, 0, 2, 0, 0, 0, 3, 0, 0, 0, 4})
			check(first, true, nil)
			check(second, true, []byte{19, 13, 1, 0, 0, 0, 5, 0, 0, 0, 6, 0, 0, 0, 7, 0, 0, 0, 8})
			check(nil, true, []byte{18, 0, 1, 19, 13, 0})
			check(nil, false, []byte{18, 0, 0})
			check([]int32{0, 0, 0, 0}, false, append([]byte{18, 0, 4, 19, 13, 1}, make([]byte, 16)...))
			check(nil, false, []byte{18, 0, 0, 19, 13, 0})
		})
	}
}
