package world

import (
	"os"
	"path/filepath"
	"testing"
)

// Remote explorer searches in a normal 26.2 world left unused zero-byte
// regions beside files with real starts. Short nonempty headers are errors.
func TestEmptyStructureRegion(t *testing.T) {
	dir := t.TempDir()
	const dim = "minecraft:overworld"
	path := regionFileName(DimensionDir(dir, dim), -1, -2)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	write := func(raw []byte) {
		t.Helper()
		if err := os.WriteFile(path, raw, 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(nil)
	region, err := ReadRegionFile(path)
	if err != nil || len(region) != 0 {
		t.Fatalf("empty region %v: %v", region, err)
	}
	provider := &subsetCaptureProvider{}
	w := NewProvided(nil, 1, provider)
	t.Cleanup(w.Stop)
	if err := w.LoadDimension(dir, dim, 0, 16); err != nil {
		t.Fatal(err)
	}
	if err := w.CaptureDimensionSave(0, 16, nil, nil).Write(dir, dim); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() != 0 || len(provider.calls) != 0 {
		t.Fatalf("untouched region %v err=%v calls=%v", info, err, provider.calls)
	}
	target := Pos{-16, 0, -528}
	w.SetBlock(target, Stone)
	save := w.CaptureDimensionChunksWithTicks(0, 16, nil, nil, map[[2]int32]SavedChunkTicks{{-1, -33}: {}})
	if err := save.WriteMerged(dir, dim); err != nil {
		t.Fatal(err)
	}
	rows, err := ReadRegionFile(path)
	if err != nil || len(rows) != 1 || rows[[2]int32{31, 31}]["Status"] != "minecraft:full" {
		t.Fatalf("first column write %d rows: %v", len(rows), err)
	}
	cold := NewProvided(nil, 1, provider)
	t.Cleanup(cold.Stop)
	if err := cold.LoadDimension(dir, dim, 0, 16); err != nil {
		t.Fatal(err)
	}
	if got := cold.GetBlock(target); got != Stone {
		t.Fatalf("restored state %v", got)
	}
	for _, size := range []int{1, 4096, 8191} {
		write(make([]byte, size))
		if _, err := ReadRegionFile(path); err == nil {
			t.Fatalf("accepted truncated region of size %d", size)
		}
		if err := save.WriteMerged(dir, dim); err == nil {
			t.Fatalf("overwrote truncated region of size %d", size)
		}
		if info, err := os.Stat(path); err != nil || info.Size() != int64(size) {
			t.Fatalf("changed short region: %v %v", info, err)
		}
	}
}
