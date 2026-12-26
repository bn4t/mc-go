package server

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestPickBlockStoredFields(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 3, Y: 60, Z: 5}
	state := mkBlockState(t, "chain_command_block", nil)
	d.w.SetBlock(pos, state)
	fields := map[string]any{"powered": int8(1), "conditionMet": int8(1), "Command": "say test", "auto": int8(1), "SuccessCount": int32(14)}
	s.restoreGenericBlockEntity(d, pos, "minecraft:command_block", fields)
	before, _ := s.blockEntitySaveMap(d, pos)
	it := pickedBlockStack(state, true)
	s.addPickedBlockData(d, pos, state, &it)
	want := map[string]any{"auto": int8(1), "Command": "say test", "SuccessCount": int32(14), "TrackOutput": int8(1), "UpdateLastExecution": int8(1)}
	if it.BlockEntityData.Type != "minecraft:command_block" || !reflect.DeepEqual(it.BlockEntityData.compound(), want) {
		t.Fatalf("picked command block %s %#v", it.BlockEntityData.Type, it.BlockEntityData.compound())
	}
	after, _ := s.blockEntitySaveMap(d, pos)
	if !reflect.DeepEqual(after, before) || after["powered"] != int8(1) || after["conditionMet"] != int8(1) {
		t.Fatal("pick changed the source")
	}
	restored := itemFromNBT(itemNBT(it))
	if !reflect.DeepEqual(restored.BlockEntityData.compound(), want) {
		t.Fatal("saved item lost its command data")
	}
}

func TestPickCopperChestEmptyContainer(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 4, Y: 64, Z: 3}
	for _, name := range []string{"chest", "trapped_chest", "shulker_box", "barrel", "copper_chest", "waxed_oxidized_copper_chest"} {
		state := mkBlockState(t, name, nil)
		d.w.SetBlock(pos, state)
		it := pickedBlockStack(state, true)
		s.addPickedBlockData(d, pos, state, &it)
		if name == "copper_chest" || name == "waxed_oxidized_copper_chest" {
			v, ok := itemComponentsNBT(it)["minecraft:container"].(nbt.List)
			if !ok || v.Elem != nbt.TagEnd || len(v.Items) != 0 {
				t.Fatalf("%s expected explicit empty container", name)
			}
			if restored := itemFromNBT(itemNBT(it)); !menuRemoteStackEqual(it, restored) {
				t.Fatalf("%s did not survive item save", name)
			}
		} else if it.Contents != nil || len(itemComponentsNBT(it)) != 0 {
			t.Fatalf("%s has components", name)
		}
	}
}
