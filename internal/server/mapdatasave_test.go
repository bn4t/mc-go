package server

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
)

func TestNativeMapDerivationAndSaveReceipts(t *testing.T) {
	root := t.TempDir()
	dir := nativeMapDirectory(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	colors := make([]byte, mapColorCount)
	colors[3] = 201
	banners := nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{
		"pos": []int32{-117, 65, 128}, "color": "blue", "name": map[string]any{"text": "West"},
	}}}
	frames := nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{
		"pos": []int32{-118, 65, 128}, "rotation": int32(180), "entity_id": int32(42),
	}}}
	source := map[string]any{
		"dimension": "minecraft:the_nether", "xCenter": int32(-128), "zCenter": int32(128),
		"colors": colors, "banners": banners, "frames": frames,
		"trackingPosition": int8(0), "unlimitedTracking": int8(1),
	}
	sourcePath := filepath.Join(dir, "7.dat")
	if err := writeNativeSavedDataPayload(sourcePath, source); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(dir, nativeMapIndexFile)
	if err := writeNativeSavedDataPayload(indexPath, map[string]any{"map": int32(1)}); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatal(err)
	}

	var store mapStore
	if err := store.loadNative(root); err != nil {
		t.Fatal(err)
	}
	if clean := store.captureNativeSave(); len(clean.records) != 0 {
		t.Fatal("loading existing records dirtied a save")
	}
	if id := store.derive(7, mapPostLock); id != 8 {
		t.Fatalf("locked map ID=%d, want 8 after the existing record", id)
	}
	first := store.captureNativeSave()
	if id := store.derive(7, mapPostScale); id != 9 {
		t.Fatalf("scaled map ID=%d, want 9", id)
	}
	if err := first.write(root); err != nil {
		t.Fatal(err)
	}
	store.completeNativeSave(first.revision)
	if _, err := os.Stat(filepath.Join(dir, "9.dat")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("first snapshot published a later allocation: %v", err)
	}
	locked, err := readNativeSavedDataPayload(filepath.Join(dir, "8.dat"))
	if err != nil {
		t.Fatal(err)
	}
	wantLocked := map[string]any{
		"dimension": "minecraft:the_nether", "xCenter": int32(-128), "zCenter": int32(128),
		"colors": colors, "banners": banners, "locked": int8(1),
		"trackingPosition": int8(0), "unlimitedTracking": int8(1),
	}
	if !reflect.DeepEqual(locked, wantLocked) {
		t.Fatalf("locked map changed the imported colors, banners, or map flags: %v", locked["banners"])
	}
	second := store.captureNativeSave()
	if len(second.records) != 1 || second.next != 10 {
		t.Fatalf("save receipt lost a later allocation or replayed an earlier one: count=%d next=%d", len(second.records), second.next)
	}
	if err := second.write(root); err != nil {
		t.Fatal(err)
	}
	store.completeNativeSave(second.revision)
	scaled, err := readNativeSavedDataPayload(filepath.Join(dir, "9.dat"))
	if err != nil {
		t.Fatal(err)
	}
	wantScaled := map[string]any{
		"dimension": "minecraft:the_nether", "xCenter": int32(-192), "zCenter": int32(64),
		"scale": int8(1), "colors": make([]byte, mapColorCount),
		"trackingPosition": int8(0), "unlimitedTracking": int8(1),
	}
	if !reflect.DeepEqual(scaled, wantScaled) {
		t.Fatalf("scaled map did not reset its contents and recenter: x=%v z=%v scale=%v",
			scaled["xCenter"], scaled["zCenter"], scaled["scale"])
	}
	index, err := readNativeSavedDataPayload(indexPath)
	if err != nil || index["map"] != int32(9) {
		t.Fatalf("saved map index=%v err=%v, want 9", index, err)
	}
	if got, err := os.ReadFile(sourcePath); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("deriving and saving replaced the imported source: %v", err)
	}
}

// An edit can overlap an allocation save or an older edit of the same ID.
func TestMapPixelSaveRevisions(t *testing.T) {
	root := t.TempDir()
	var ms mapStore
	id := ms.create("minecraft:overworld", 0, 0)
	before := ms.captureNativeSave()
	if !before.updateIndex || before.revision == 0 {
		t.Fatal("missing allocation receipt")
	}
	edit := func(color byte) {
		t.Helper()
		ms.mu.Lock()
		defer ms.mu.Unlock()
		md := ms.data[id]
		plane := make([]byte, mapColorCount)
		copy(plane, md.colors)
		plane[200] = color
		md.colors = plane
		ms.publishLocked(id, md)
	}
	check := func(snapshot nativeMapSnapshot, want byte) {
		t.Helper()
		if err := snapshot.write(root); err != nil {
			t.Fatal(err)
		}
		ms.completeNativeSave(snapshot.revision)
		saved, err := readNativeSavedDataPayload(filepath.Join(nativeMapDirectory(root), "0.dat"))
		if err != nil {
			t.Fatal(err)
		}
		pixels, ok := saved["colors"].([]byte)
		if !ok || len(pixels) != mapColorCount || pixels[200] != want {
			t.Fatalf("persisted color should be %d", want)
		}
	}
	edit(5)
	check(before, 0)
	after := ms.captureNativeSave()
	if after.updateIndex || len(after.records) != 1 || after.revision <= before.revision {
		t.Fatalf("bad pixel receipt %+v", after)
	}
	index := filepath.Join(nativeMapDirectory(root), nativeMapIndexFile)
	// Replacing the index with a directory makes an accidental write fail.
	if err := os.Rename(index, index+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(index, 0700); err != nil {
		t.Fatal(err)
	}
	edit(12)
	check(after, 5)
	if err := os.Rename(index, index+".directory"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(index+".old", index); err != nil {
		t.Fatal(err)
	}
	last := ms.captureNativeSave()
	if last.updateIndex || len(last.records) != 1 || last.revision <= after.revision {
		t.Fatal("later edit acknowledged by stale write")
	}
	if n := ms.create("minecraft:overworld", 128, 0); n != 1 {
		t.Fatalf("next id %d", n)
	}
	check(last, 12)
	pending := ms.captureNativeSave()
	if _, ok := pending.records[1]; !ok || len(pending.records) != 1 || !pending.updateIndex {
		t.Fatal("allocation lost during pixel save")
	}
	if err := pending.write(root); err != nil {
		t.Fatal(err)
	}
	ms.completeNativeSave(pending.revision)
	if ss := ms.captureNativeSave(); len(ss.records) != 0 || ss.updateIndex {
		t.Fatal("save left stale map changes")
	}
	var restored mapStore
	if err := restored.loadNative(root); err != nil {
		t.Fatal(err)
	}
	if got, ok := restored.get(0); !ok || got.colors[200] != 12 || restored.next != 2 {
		t.Fatal("lost pixels or allocation at cold load")
	}
}
