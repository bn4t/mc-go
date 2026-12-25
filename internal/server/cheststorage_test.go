package server

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestChestStorageFamilyNativePersistence(t *testing.T) {
	for _, name := range []string{"chest", "trapped_chest", "copper_chest", "waxed_weathered_copper_chest"} {
		t.Run(name, func(t *testing.T) {
			s := nativeSaveTestServer(t)
			s.SetFrozen(true)
			pos := world.Pos{X: 1, Y: 0, Z: 1}
			s.runSetblock("P", []string{"1", "0", "1", name + `{CustomName:"Cargo",lock:{items:"stick"},Items:[{Slot:0b,id:"minecraft:diamond",count:7}]}`})
			assertStorage := func(core *Server, phase string) {
				d := core.dims[dimOverworld]
				c := core.peekChest(d, pos)
				if c == nil || c.slots[0].ID != world.ItemIDs["diamond"] || c.slots[0].Count != 7 || d.beNames[pos] != "Cargo" {
					t.Fatalf("%s %s stored=%v name=%q", name, phase, c != nil, d.beNames[pos])
				}
				fields, ok := core.blockEntitySaveMap(d, pos)
				if !ok || fields["CustomName"] != "Cargo" || !reflect.DeepEqual(fields["lock"], map[string]any{"items": "minecraft:stick"}) {
					t.Fatalf("saved fields=%#v", fields)
				}
			}
			assertStorage(s, "before save")
			if err := s.SaveWorld(); err != nil {
				t.Fatal(err)
			}
			restored := nativeSaveTestServer(t)
			restored.WorldDir = s.WorldDir
			if err := restored.LoadWorld(); err != nil {
				t.Fatal(err)
			}
			assertStorage(restored, "after reload")
		})
	}
}

func TestStyledContainerNameNativeRoundTrip(t *testing.T) {
	s := nativeSaveTestServer(t)
	s.SetFrozen(true)
	name := map[string]any{
		"text": "Cargo", "color": "gold", "bold": int8(1),
		"extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": " stores", "italic": int8(1)}}},
	}
	for x, kind := range []string{"chest", "barrel"} {
		pos := world.Pos{X: x + 1, Z: 1}
		state, _ := world.BlockState(kind)
		d := s.dims[dimOverworld]
		s.setSilentBlock(d, pos, state)
		s.restoreBlockEntity(d, map[string]any{
			"id": "minecraft:" + kind, "x": int32(pos.X), "y": int32(pos.Y), "z": int32(pos.Z),
			"CustomName": name,
		})
	}
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	restarted := nativeSaveTestServer(t)
	restarted.WorldDir = s.WorldDir
	if err := restarted.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	d := restarted.dims[dimOverworld]
	for x, kind := range []string{"chest", "barrel"} {
		pos := world.Pos{X: x + 1, Z: 1}
		got, ok := restarted.blockEntitySaveMap(d, pos)
		if !ok || !reflect.DeepEqual(got["CustomName"], name) {
			t.Fatalf("cold %s CustomName = %#v, want %#v", kind, got["CustomName"], name)
		}
	}
}
