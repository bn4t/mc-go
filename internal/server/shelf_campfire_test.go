package server

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestShelfAndCampfireSnapshots(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	for _, tc := range []struct {
		block, id string
		capacity  int
	}{
		{"oak_shelf", "minecraft:shelf", 3}, {"pale_oak_shelf", "minecraft:shelf", 3},
		{"chiseled_bookshelf", "minecraft:chiseled_bookshelf", 6},
		{"campfire", "minecraft:campfire", 4}, {"soul_campfire", "minecraft:campfire", 4},
	} {
		s.runSetblock("", []string{"8", "-60", "8", tc.block, "strict"})
		state := d.w.GetBlock(pos)
		fields, ok := s.blockEntitySaveMap(d, pos)
		if !ok || fields["id"] != tc.id || len(fields["Items"].(nbt.List).Items) != 0 {
			t.Fatalf("%s fresh fields %#v", tc.block, fields)
		}
		held := ItemStack{ID: world.ItemIDs[tc.block], Count: 1, Name: "Shelf"}
		held.putContained(tc.capacity-1, ItemStack{ID: world.ItemIDs["paper"], Count: 3, Name: "Keep"})
		held.putContained(tc.capacity, ItemStack{ID: world.ItemIDs["stick"], Count: 4})
		held.putContained(255, ItemStack{ID: world.ItemIDs["diamond"], Count: 5})
		data, err := newItemBlockEntityData(tc.id, map[string]any{
			"Items":      itemsNBT([]ItemStack{{ID: world.ItemIDs["coal"], Count: 7}}),
			"CustomName": "Inner", "last_interacted_slot": int32(4), "align_items_to_bottom": int8(1),
			"CookingTimes": []int32{-1, 7}, "CookingTotalTimes": []int32{15, 16, 17, 18, 19},
		})
		if err != nil {
			t.Fatal(err)
		}
		held.BlockEntityData = data
		before := itemNBT(held)
		if !s.applyPlacedStorage(d, pos, state, held) {
			t.Fatalf("%s skipped", tc.block)
		}
		saved, ok := s.blockEntitySaveMap(d, pos)
		if !ok || saved["CustomName"] != nil || !reflect.DeepEqual(saved["components"], map[string]any{"minecraft:custom_name": "Shelf"}) {
			t.Fatalf("%s fields %#v", tc.block, saved)
		}
		list := saved["Items"].(nbt.List)
		if want := itemsNBT(held.Contents[:tc.capacity]); !reflect.DeepEqual(list, want) {
			t.Fatalf("%s items %#v", tc.block, list)
		}
		if !reflect.DeepEqual(itemNBT(held), before) {
			t.Fatal("placement changed held item")
		}
		var update map[string]any
		switch tc.id {
		case "minecraft:chiseled_bookshelf":
			if saved["last_interacted_slot"] != int32(4) {
				t.Fatal("lost bookshelf slot")
			}
		case "minecraft:shelf":
			if saved["align_items_to_bottom"] != int8(1) {
				t.Fatal("lost alignment")
			}
			update = map[string]any{"Items": list, "align_items_to_bottom": int8(1)}
		case "minecraft:campfire":
			if !reflect.DeepEqual(saved["CookingTimes"], []int32{-1, 7, 0, 0}) || !reflect.DeepEqual(saved["CookingTotalTimes"], []int32{15, 16, 17, 18}) {
				t.Fatal("timer arrays")
			}
			update = map[string]any{"Items": list}
		}
		raw := blockEntityUpdateTag(strings.TrimPrefix(tc.id, "minecraft:"), saved)
		if update == nil {
			if len(raw) != 0 {
				t.Fatalf("%s unexpected update %x", tc.block, raw)
			}
		} else {
			value, err := nbt.ReadUnnamed(bytes.NewReader(raw))
			if err != nil || !reflect.DeepEqual(value, update) {
				t.Fatalf("%s update %v %v", tc.block, value, err)
			}
		}
		delete(d.genericBE, pos)
		s.restoreBlockEntity(d, saved)
		after, ok := s.blockEntitySaveMap(d, pos)
		if !ok || !reflect.DeepEqual(saved, after) {
			t.Fatalf("%s restore %#v", tc.block, after)
		}
		list.Items[0].(map[string]any)["count"] = int32(99)
		if got, _ := s.blockEntitySaveMap(d, pos); !reflect.DeepEqual(got, after) {
			t.Fatal("caller mutation reached restored block")
		}
		s.runSetblock("", []string{"8", "-60", "8", "stone", "strict"})
		if d.genericBE[pos] != nil {
			t.Fatal("stale block entity")
		}
	}
}

func TestPickedShelfComponents(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	state := mkBlockState(t, "oak_shelf", nil)
	d.w.SetBlock(pos, state)
	var previous ItemStack
	var encoded []byte
	for i, source := range []string{
		`oak_shelf[custom_name="Here",lock={items:"stick"},container=[{slot:0,item:"stone"}],container_loot={loot_table:"demo:one"}]`,
		`oak_shelf[container_loot={loot_table:"demo:one"},container=[{slot:0,item:"stone"}],lock={items:"stick"},custom_name="Here"]`,
	} {
		held, _, ok := s.parseItemStack([]string{source}, 1)
		if !ok || !s.applyPlacedStorage(d, pos, state, held) {
			t.Fatalf("failed placement %s", source)
		}
		before, _ := s.blockEntitySaveMap(d, pos)
		picked := pickedBlockStack(state, true)
		s.addPickedBlockData(d, pos, state, &picked)
		if picked.Name != "Here" || picked.LootTable != "demo:one" || picked.ContainerLock == "" || picked.containedAt(0).ID != world.ItemIDs["stone"] {
			t.Fatalf("missing components %v", itemNBT(picked))
		}
		if got := picked.BlockEntityData.compound(); !reflect.DeepEqual(got, map[string]any{"align_items_to_bottom": int8(0)}) {
			t.Fatalf("unconsumed data %v", got)
		}
		after, _ := s.blockEntitySaveMap(d, pos)
		if !reflect.DeepEqual(before, after) {
			t.Fatal("picked stack changed shelf")
		}
		var b protocol.Buffer
		writeSlot(&b, picked)
		if i > 0 && (!samePickItem(previous, picked) || bytes.Equal(encoded, b.Bytes())) {
			t.Fatal("component order and value not independent")
		}
		previous, encoded = picked, b.Bytes()
	}
	empty := ItemStack{ID: world.ItemIDs["oak_shelf"], Count: 1}
	if !s.applyPlacedStorage(d, pos, state, empty) {
		t.Fatal("plain shelf skipped")
	}
	s.addPickedBlockData(d, pos, state, &empty)
	if empty.Name != "" || empty.Contents != nil || empty.ContainerLock != "" || empty.LootTable != "" || d.genericBE[pos].componentOrder != "" {
		t.Fatal("previous stack leaked into fresh shelf")
	}
}

func TestPlacedComponentOrderFilter(t *testing.T) {
	it := ItemStack{patchOrder: string([]byte{compBlockEntityData, compCustomData, compContainer, compBlockState, compRepairCost, compCustomName})}
	saved := map[string]any{
		"minecraft:custom_name": "Label",
		"minecraft:custom_data": map[string]any{"x": int32(3)},
	}
	order := it.retainedComponentOrder(saved)
	if order != string([]byte{compCustomData, compCustomName}) {
		t.Fatalf("retained component IDs %x", order)
	}
	if it.retainedComponentOrder(nil) != "" {
		t.Fatal("kept consumed components")
	}
}
