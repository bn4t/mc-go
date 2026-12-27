package server

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestPrimedTNTNativeColumnCountdown(t *testing.T) {
	seed := nativeSaveTestServer(t)
	root := world.DimensionDir(seed.WorldDir, dimOverworld)
	key := [2]int32{-1, 0}
	id := []int32{-1, 2, 3, 4}
	pos := nbt.List{Elem: nbt.TagDouble, Items: []any{-.5, 2.0, .5}}
	display := map[string]any{"Name": "minecraft:oak_log", "Properties": map[string]any{"axis": "x"}}
	known := map[string]any{"id": "minecraft:tnt", "UUID": id, "Pos": pos, "fuse": int16(2), "NoGravity": int8(1), "explosion_power": float32(0), "block_state": display}
	opaque := map[string]any{"id": "minecraft:tnt", "UUID": []int32{5, 6, 7, 8}, "Pos": pos, "fuse": int16(1), "block_state": map[string]any{"Name": "test:unknown"}, "sentinel": int16(31)}
	if err := world.SaveEntityRegions(root, map[[2]int32][]map[string]any{key: {known, opaque}}); err != nil {
		t.Fatal(err)
	}
	s := nativeSaveTestServer(t)
	s.WorldDir = seed.WorldDir
	d := s.dims[dimOverworld]
	if err := s.restoreEntities(d); err != nil {
		t.Fatal(err)
	}
	s.parkNativeRootsOwned()
	check := func(fuse int16) {
		t.Helper()
		if err := s.saveEntityRegions(d); err != nil {
			t.Fatal(err)
		}
		rows, err := world.LoadEntityRegionChunk(root, key)
		if err != nil {
			t.Fatal(err)
		}
		live, other := 0, 0
		for _, row := range rows {
			if reflect.DeepEqual(row, opaque) {
				other++
				continue
			}
			if !reflect.DeepEqual(row["UUID"], id) || row["fuse"] != fuse || row["explosion_power"] != float32(0) || !reflect.DeepEqual(row["block_state"], display) {
				t.Fatalf("fuse %d saved %#v", fuse, row)
			}
			live++
		}
		if other != 1 || live > 1 || (live == 1) != (fuse > 0) {
			t.Fatalf("fuse %d live %d opaque %d", fuse, live, other)
		}
	}
	e := s.entityByUUID(uuidFromInts(id))
	if e == nil || !e.Dormant || !e.awaitingColumn || e.Fuse != 2 {
		t.Fatal("pending charge")
	}
	s.activateNativeWindowOwned(d, [][2]int{{0, 0}})
	s.mobTickWithItems(nil)
	check(2)
	s.activateNativeWindowOwned(d, [][2]int{{-1, 0}})
	s.mobTickWithItems(nil)
	if e.Dormant || e.awaitingColumn || e.Fuse != 1 {
		t.Fatal("first active tick")
	}
	check(1)
	s.mobTickWithItems(nil)
	if _, ok := s.entities.GetPtr(e.ID); ok {
		t.Fatal("expired primed TNT")
	}
	check(0)
}
