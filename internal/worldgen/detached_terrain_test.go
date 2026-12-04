package worldgen

import (
	"reflect"
	"slices"
	"sync"
	"testing"
)

func TestDetachedTerrainMatchesFullAndBiomeOnlyWarmup(t *testing.T) {
	data := Vanilla()
	live, err := NewGenerator(data, "overworld", "overworld", 12345)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := NewGenerator(data, "overworld", "overworld", 12345)
	if err != nil {
		t.Fatal(err)
	}
	var keys = [][2]int32{{256, -256}, {257, -256}, {-256, 256}}
	// The detached source starts with a biome-only row for one chunk,
	// while the reference computes the same row from its full context.
	live.ChunkBiomes(keys[0][0], keys[0][1], nil)
	batch := live.NewDetachedTerrainBatch(keys)
	if batch == nil {
		t.Fatal("unstructured generator has no detached terrain batch")
	}
	columns := make([]*ProtoChunk, len(keys))
	var workers sync.WaitGroup
	for i, key := range keys {
		workers.Go(func() { columns[i] = batch.Terrain(key[0], key[1]) })
	}
	workers.Wait()
	for i, key := range keys {
		want := serial.Terrain(key[0], key[1])
		if !reflect.DeepEqual(columns[i], want) {
			t.Errorf("detached raw column %v differs in terrain, biomes or fluid marks", key)
		}
	}
	if len(live.biomeCache) != 1 {
		t.Fatalf("workers leaked coordinate cache entries into the live generator: %d", len(live.biomeCache))
	}
	// A foreground biome lookup with identical output retains its row.
	winner := live.ChunkBiomes(keys[1][0], keys[1][1], nil)
	if !batch.PublishBiomes(keys) {
		t.Fatal("matching biome rows rejected")
	}
	if !slices.Equal(live.biomeCache[keys[1]], columns[1].Biomes) || &winner[0] != &live.biomeCache[keys[1]][0] {
		t.Fatal("publishing replaced the foreground biome row or changed its contents")
	}
}

func TestDetachedTerrainBiomeCacheConflictDiscardsBatch(t *testing.T) {
	g, err := NewGenerator(Vanilla(), "overworld", "overworld", 12345)
	if err != nil {
		t.Fatal(err)
	}
	keys := [][2]int32{{0, 0}, {1, 0}}
	batch := g.NewDetachedTerrainBatch(keys)
	batch.local.biomeCache[keys[0]] = []string{"plains"}
	batch.local.biomeCache[keys[1]] = []string{"forest"}
	g.biomeCache[keys[0]] = []string{"meadow"}
	if batch.PublishBiomes(keys) {
		t.Fatal("accepted incompatible live biome row")
	}
	if !slices.Equal(g.biomeCache[keys[0]], []string{"meadow"}) || g.biomeCache[keys[1]] != nil {
		t.Fatal("conflicting batch published a subset or replaced the live row")
	}
}
