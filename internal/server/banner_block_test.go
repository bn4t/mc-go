package server

import (
	"bytes"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestBannerBlockSnapshots(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	for _, block := range []string{"blue_banner", "blue_wall_banner"} {
		s.runSetblock("", []string{"8", "-60", "8", block, "strict"})
		state := d.w.GetBlock(pos)
		if g := d.genericBE[pos]; g == nil || g.id != "minecraft:banner" {
			t.Fatalf("no banner on %s", block)
		}
		held, _, ok := s.parseItemStack([]string{`blue_banner[custom_data={n:1},block_entity_data={id:"banner",CustomName:"Inner"},custom_name="Outer",banner_patterns=[{pattern:"cross",color:"blue"},{pattern:"stripe_top",color:"yellow"}]]`}, 1)
		if !ok || !s.applyPlacedStorage(d, pos, state, held) {
			t.Fatalf("cannot apply to %s", block)
		}
		before, ok := s.blockEntitySaveMap(d, pos)
		if !ok || before["CustomName"] != "Outer" {
			t.Fatalf("saved %v", before)
		}
		g := d.genericBE[pos]
		update, err := nbt.ReadUnnamed(bytes.NewReader(blockEntityUpdateTag("banner", g.fields)))
		if err != nil || !reflect.DeepEqual(update, g.fields) {
			t.Fatalf("update=%v fields=%v err=%v", update, g.fields, err)
		}
		delete(d.genericBE, pos)
		s.restoreBlockEntity(d, before)
		for _, data := range []bool{false, true} {
			picked := pickedBlockStack(state, data)
			pickBannerBlock(d.genericBE[pos], &picked)
			if picked.Name != "Outer" || picked.ID != held.ID || picked.Count != 1 || picked.BannerPatterns != "cross:blue,stripe_top:yellow" || picked.CustomData != held.CustomData || picked.BlockEntityData != (itemBlockEntityData{}) {
				t.Fatalf("%s data=%v picked=%v", block, data, itemNBT(picked))
			}
		}
		after, _ := s.blockEntitySaveMap(d, pos)
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("restore/pick changed block %v -> %v", before, after)
		}
		empty := ItemStack{ID: held.ID, Count: 1}
		if !s.applyPlacedStorage(d, pos, state, empty) {
			t.Fatal("fresh placement failed")
		}
		pickBannerBlock(d.genericBE[pos], &empty)
		if empty != (ItemStack{ID: held.ID, Count: 1}) || d.genericBE[pos].componentOrder != "" {
			t.Fatalf("stale banner %v", itemNBT(empty))
		}
		s.runSetblock("", []string{"8", "-60", "8", "stone", "strict"})
		if d.genericBE[pos] != nil {
			t.Fatal("banner on stone")
		}
	}
}

func TestBannerBlockLayers(t *testing.T) {
	layers := nbt.List{Elem: nbt.TagCompound, Items: []any{
		map[string]any{"pattern": "minecraft:cross", "color": "gray", "extra": int32(8)},
		map[string]any{"pattern": "missing", "color": "red"},
		map[string]any{"pattern": "circle", "color": "minecraft:blue"},
		map[string]any{"pattern": "base", "color": "yellow"},
	}}
	fields := bannerBlockFields(map[string]any{"CustomName": map[string]any{"color": "gold"}, "patterns": layers})
	want := nbt.List{Elem: nbt.TagCompound, Items: []any{
		map[string]any{"pattern": "minecraft:cross", "color": "gray"},
		map[string]any{"pattern": "minecraft:base", "color": "yellow"},
	}}
	if !reflect.DeepEqual(fields, map[string]any{"patterns": want}) {
		t.Fatalf("filtered fields %v", fields)
	}
}
