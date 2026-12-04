package world

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"runtime"
	"testing"

	"mc-go/internal/nbt"
)

func fullRegionEncodingFixture(t *testing.T) (*DimensionSaveSnapshot, []chunkKey) {
	t.Helper()
	keys := []chunkKey{{0, 0}, {1, 0}, {0, 1}, {1, 1}}
	w := New(nil, 4)
	t.Cleanup(w.Stop)
	for _, key := range keys {
		w.SetBlock(Pos{X: int(key.X)*16 + 3, Y: 7, Z: int(key.Z)*16 + 5}, Stone)
	}
	snapshot := w.CaptureDimensionSave(-16, 32, func(cx, cz int) []map[string]any {
		return []map[string]any{{
			"id": "minecraft:chest", "x": int32(cx*16 + 3), "y": int32(7), "z": int32(cz*16 + 5),
		}}
	}, func(cx, cz int) *ChunkLight {
		return &ChunkLight{Sky: map[int][]byte{0: bytes.Repeat([]byte{byte(11 + cx + cz)}, 2048)}}
	})
	w.Stop()
	if snapshot.err != nil || len(snapshot.regions[chunkKey{}]) != len(keys) {
		t.Fatalf("capture selected %d columns: %v", len(snapshot.regions[chunkKey{}]), snapshot.err)
	}
	snapshot.regions[chunkKey{}] = keys
	return snapshot, keys
}

func TestDimensionSaveFullRegionParallelMatchesSerial(t *testing.T) {
	snapshot, keys := fullRegionEncodingFixture(t)
	before := runtime.GOMAXPROCS(1)
	t.Cleanup(func() { runtime.GOMAXPROCS(before) })

	for _, fixture := range []struct {
		name  string
		codec RegionCodec
	}{{"deflate", RegionDeflate}, {"none", RegionNone}, {"lz4", RegionLZ4}} {
		t.Run(fixture.name, func(t *testing.T) {
			snapshot.SetRegionCompression(fixture.codec)
			var regionBytes [2][]byte
			var reopened [2]map[[2]int32]map[string]any
			for i, cores := range []int{1, 4} {
				runtime.GOMAXPROCS(cores)
				dir := t.TempDir()
				if err := snapshot.Write(dir, "test:dimension"); err != nil {
					t.Fatal(err)
				}
				path := regionFileName(DimensionDir(dir, "test:dimension"), 0, 0)
				var err error
				reopened[i], err = ReadRegionFile(path)
				if err != nil || len(reopened[i]) != len(keys) {
					t.Fatalf("P%d reopened %d columns: %v", cores, len(reopened[i]), err)
				}
				regionBytes[i], err = os.ReadFile(path)
				if err != nil || len(regionBytes[i]) < 2*regionSectors {
					t.Fatalf("P%d region read returned %d bytes: %v", cores, len(regionBytes[i]), err)
				}
				// Exclude the native wall-clock timestamps from the comparison.
				clear(regionBytes[i][regionSectors : 2*regionSectors])
			}
			if !bytes.Equal(regionBytes[0], regionBytes[1]) || !reflect.DeepEqual(reopened[0], reopened[1]) {
				t.Fatal("parallel save changed the encoded or reopened region")
			}
		})
	}
}

func TestDimensionSaveFullRegionParallelReturnsFirstError(t *testing.T) {
	snapshot, keys := fullRegionEncodingFixture(t)
	before := runtime.GOMAXPROCS(1)
	t.Cleanup(func() { runtime.GOMAXPROCS(before) })

	dir := t.TempDir()
	if err := snapshot.Write(dir, "test:dimension"); err != nil {
		t.Fatal(err)
	}
	path := regionFileName(DimensionDir(dir, "test:dimension"), 0, 0)
	prior, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	first := snapshot.chunks[keys[1]]
	first.entities = []map[string]any{
		{"bad": nbt.List{Elem: nbt.TagByte, Items: []any{int32(1)}}},
	}
	snapshot.chunks[keys[1]] = first
	second := snapshot.chunks[keys[2]]
	second.entities = []map[string]any{{"bad": true}}
	snapshot.chunks[keys[2]] = second

	for _, cores := range []int{1, 4} {
		runtime.GOMAXPROCS(cores)
		if err := snapshot.Write(dir, "test:dimension"); !errors.Is(err, nbt.ErrBadList) {
			t.Fatalf("P%d save error = %v, want first input error %v", cores, err, nbt.ErrBadList)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, prior) {
		t.Fatalf("record error changed the existing region: %v", err)
	}
}
