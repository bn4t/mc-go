package world

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
)

func TestReferencedStructureColdPromotion(t *testing.T) {
	const id, dimension = "minecraft:village_savanna", "minecraft:overworld"
	const x, z = -66, -98
	dir := t.TempDir()
	path := regionFileName(DimensionDir(dir, dimension), x>>5, z>>5)
	key := [2]int32{x & 31, z & 31}
	start := func(count int32, placed int8) map[string]any {
		return map[string]any{"id": id, "references": count, "ChunkX": int32(x), "ChunkZ": int32(z), "Children": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"placed": placed}}}}
	}
	compound := func() map[string]any {
		t.Helper()
		region, err := ReadRegionFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(region) != 1 || region[key] == nil {
			t.Fatalf("missing physical slot %v in %s", key, path)
		}
		return region[key]
	}
	check := func(root map[string]any, status string, want map[string]any) {
		t.Helper()
		structures := root["structures"].(map[string]any)
		starts := structures["starts"].(map[string]any)
		if root["Status"] != status || !reflect.DeepEqual(starts[id], want) {
			t.Fatalf("%v starts %#v", root["Status"], starts)
		}
	}
	provider := &subsetCaptureProvider{}
	w := NewProvided(nil, 1, provider)
	t.Cleanup(w.Stop)
	first := start(0, 0)
	w.ReferenceStructure(x, z, id, map[string]any{id: first}, 490)
	snap := w.CaptureDimensionSave(0, 16, nil, nil)
	first["references"] = int32(99)
	first["Children"].(nbt.List).Items[0].(map[string]any)["placed"] = int8(99)
	if err := snap.Write(dir, dimension); err != nil {
		t.Fatal(err)
	}
	if len(provider.calls) != 0 {
		t.Fatalf("remote save generated %v", provider.calls)
	}
	partial := compound()
	check(partial, "minecraft:structure_starts", start(1, 0))
	if partial["LastUpdate"] != int64(490) || len(partial["sections"].(nbt.List).Items) != 1 {
		t.Fatalf("partial update %v", partial)
	}
	reload := func() *World {
		t.Helper()
		world := NewProvided(nil, 1, provider)
		t.Cleanup(world.Stop)
		if err := world.LoadDimension(dir, dimension, 0, 16); err != nil {
			t.Fatal(err)
		}
		seen := 0
		world.ForEachReferencedStructure(func(cx, cz int32, name string) {
			if cx != x || cz != z || name != id {
				t.Errorf("reference %d %d %q", cx, cz, name)
			}
			seen++
		})
		if seen != 1 {
			t.Fatalf("restored %d references", seen)
		}
		return world
	}
	cold := reload()
	if err := cold.CaptureDimensionSave(0, 16, nil, nil).Write(dir, dimension); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(partial, compound()) || len(provider.calls) != 0 {
		t.Fatal("cold save changed or materialized partial terrain")
	}
	base := cold.BaseChunk(x, z)
	if !reflect.DeepEqual(provider.calls, [][2]int{{x, z}}) {
		t.Fatalf("provider calls %v", provider.calls)
	}
	base.Sections[0][0] = Stone
	base.Structures = map[string]any{"starts": map[string]any{id: start(0, 1)}, "References": map[string]any{id: []int64{42}}}
	for _, subset := range []bool{true, false} {
		if subset {
			selected := map[[2]int32]SavedChunkTicks{{x, z}: {}}
			if err := cold.CaptureDimensionChunksWithTicks(0, 16, nil, nil, selected).WriteMerged(dir, dimension); err != nil {
				t.Fatal(err)
			}
		} else if err := cold.CaptureDimensionSave(0, 16, nil, nil).Write(dir, dimension); err != nil {
			t.Fatal(err)
		}
		full := compound()
		check(full, "minecraft:full", start(1, 1))
		if !reflect.DeepEqual(full["structures"].(map[string]any)["References"], base.Structures["References"]) {
			t.Fatal("lost neighbouring structure references")
		}
		if !reflect.DeepEqual(base.Structures["starts"].(map[string]any)[id], start(0, 1)) {
			t.Fatal("mutated published terrain")
		}
	}
	if got := reload().GetBlock(Pos{x * 16, 0, z * 16}); got != Stone || len(provider.calls) != 1 {
		t.Fatalf("full reload stone=%v provider calls %v", got, provider.calls)
	}
}

func TestReferencedStructureCounts(t *testing.T) {
	const name = "minecraft:monument"
	w := NewProvided(nil, 1, &subsetCaptureProvider{})
	t.Cleanup(w.Stop)
	for _, tc := range []struct{ x, count, actual int32 }{{2, 0, 2}, {3, -1, 3}, {4, 1, 5}, {6, 2, 6}} {
		record := map[string]any{"id": name, "ChunkX": tc.actual, "ChunkZ": int32(1), "references": tc.count}
		root := map[string]any{"Status": "minecraft:structure_starts", "opaque": []byte{7}, "structures": map[string]any{"starts": map[string]any{name: record}}}
		w.readStructureReferences(int(tc.x), 1, root)
	}
	s := w.CaptureDimensionSave(0, 16, nil, nil)
	partial := s.chunks[chunkKey{6, 1}].partial
	if len(s.chunks) != 1 || !reflect.DeepEqual(partial["opaque"], []byte{7}) {
		t.Fatal("unexpected retained partial records")
	}
	rec := partial["structures"].(map[string]any)["starts"].(map[string]any)[name].(map[string]any)
	if rec["references"] != int32(2) {
		t.Fatalf("existing count %v", rec["references"])
	}
}
