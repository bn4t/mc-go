package server

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestDecoratedPotLoad(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	s.runSetblock("", []string{"8", "-60", "8", `decorated_pot{sherds:["bad","archer_pottery_sherd","brick","missing","brick","paper","stone"],item:{id:"torch",count:7},components:{"minecraft:custom_name":"Label","minecraft:container":[{slot:0,item:"apple"}],"minecraft:pot_decorations":["emerald"]}}`, "strict"})
	state := d.w.GetBlock(pos)
	before, ok := s.blockEntitySaveMap(d, pos)
	if !ok {
		t.Fatal("pot absent")
	}
	want := nbt.List{Elem: nbt.TagString, Items: []any{"minecraft:archer_pottery_sherd", "minecraft:brick", "minecraft:brick", "minecraft:paper"}}
	if !reflect.DeepEqual(before["sherds"], want) {
		t.Fatalf("sides %v", before)
	}
	for range 2 {
		for _, data := range []bool{false, true} {
			it := pickedBlockStack(state, data)
			pickDecoratedPot(d.genericBE[pos], &it, data)
			if it.PotDeco != "archer_pottery_sherd,brick,brick,paper" || it.BlockEntityData.Type != "" {
				t.Fatalf("appearance %v", itemNBT(it))
			}
			if !data {
				if it.Name != "" || it.Contents != nil {
					t.Fatal("regular pick exposed contents")
				}
			} else {
				if it.Name != "Label" || it.containedLength() != 1 || it.containedAt(0) != (ItemStack{ID: world.ItemIDs["torch"], Count: 7}) {
					t.Fatalf("picked %v", itemNBT(it))
				}
				it.Contents[0].Count = 9
			}
		}
		if got, _ := s.blockEntitySaveMap(d, pos); !reflect.DeepEqual(got, before) {
			t.Fatal("pick mutated source")
		}
		delete(d.genericBE, pos)
		s.restoreBlockEntity(d, before)
	}
	s.runSetblock("", []string{"8", "-60", "8", "stone", "strict"})
	if d.genericBE[pos] != nil {
		t.Fatal("pot still attached")
	}
}

func TestDecoratedPotLootAndInventory(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	s.runSetblock("", []string{"8", "-60", "8", "decorated_pot", "strict"})
	state := d.w.GetBlock(pos)
	input := `decorated_pot[pot_decorations=[diamond],container_loot={loot_table:"demo:outer",seed:-5L},block_entity_data={id:"decorated_pot",LootTable:"demo:inner",LootTableSeed:12L,item:{id:"emerald"}},container=[{slot:0,item:{id:"torch",count:7}},{slot:1,item:"paper"}]]`
	held, _, ok := s.parseItemStack([]string{input}, 1)
	if !ok {
		t.Fatal("fixture")
	}
	initial := itemNBT(held)
	if !s.applyPlacedStorage(d, pos, state, held) {
		t.Fatal("pot not placed")
	}
	saved, ok := s.blockEntitySaveMap(d, pos)
	if !ok || saved["item"] != nil || saved["LootTable"] != "demo:inner" || saved["LootTableSeed"] != int64(12) {
		t.Fatalf("bad save %v", saved)
	}
	if !reflect.DeepEqual(initial, itemNBT(held)) {
		t.Fatal("held item changed")
	}
	for _, live := range []bool{true, false} {
		if !live {
			delete(d.genericBE, pos)
			s.restoreBlockEntity(d, saved)
		}
		got := pickedBlockStack(state, true)
		pickDecoratedPot(d.genericBE[pos], &got, true)
		data := got.BlockEntityData.compound()
		if got.LootTable != "demo:outer" || got.LootSeed != -5 || got.BlockEntityData.Type != potBlockID || data["LootTable"] != "demo:inner" || data["LootTableSeed"] != int64(12) || len(data) != 2 {
			t.Fatalf("table mixup %v", itemNBT(got))
		}
		if live {
			if got.containedLength() != 1 || got.containedAt(0).Count != 7 || got.containedAt(0).ID != world.ItemIDs["torch"] {
				t.Fatalf("live inventory %v", itemNBT(got))
			}
		} else if got.Contents != nil {
			t.Fatal("transient inventory restored")
		}
	}
	if !s.applyPlacedStorage(d, pos, state, ItemStack{ID: held.ID, Count: 1}) || len(d.genericBE[pos].fields) != 0 || d.genericBE[pos].componentOrder != "" {
		t.Fatal("stale fields on replacement")
	}
}

func TestDecoratedPotItemCount(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  int32
	}{{nil, 1}, {"3", 1}, {int8(-1), 1}, {int32(0), 1}, {int32(1), 1}, {float64(2.5), 2}, {int32(65), 65}, {int64(99), 99}, {int32(100), 1}} {
		src := map[string]any{"item": map[string]any{"id": "paper", "count": tc.value}}
		if got := decoratedPotFields(src)["item"].(map[string]any); got["count"] != tc.want || got["id"] != "minecraft:paper" {
			t.Fatalf("%v -> %v", src, got)
		}
	}
	for _, item := range []any{"paper", map[string]any{"id": "missing"}, map[string]any{"id": "minecraft:air"}} {
		if got := decoratedPotFields(map[string]any{"item": item}); len(got) != 0 {
			t.Fatalf("unexpected %v", got)
		}
	}
}
