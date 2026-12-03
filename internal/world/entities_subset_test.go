package world

import (
	"bytes"
	"encoding/binary"
	"mc-go/internal/nbt"
	"os"
	"path/filepath"
	"testing"
)

func TestMergeEntityRegionsDeletionAndRawNeighbor(t *testing.T) {
	dir := t.TempDir()
	row := func(marker string) map[string]any { return map[string]any{"id": "minecraft:arrow", "marker": marker} }
	if err := SaveEntityRegions(dir, map[[2]int32][]map[string]any{{0, 0}: {row("delete")}, {1, 0}: {row("opaque")}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "entities", "r.0.0.mca")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	old, stamp, err := storedRegionRecords(before)
	if err != nil {
		t.Fatal(err)
	}
	if err := MergeEntityRegions(dir, RegionDeflate, map[[2]int32][]map[string]any{{0, 0}: nil, {32, 0}: {row("moved")}}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	records, timestamps, err := storedRegionRecords(after)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := records[0]; ok {
		t.Fatal("deleted record survived")
	}
	if !bytes.Equal(old[1], records[1]) || !bytes.Equal(stamp[4:8], timestamps[4:8]) {
		t.Fatal("unselected record payload/timestamp changed")
	}
	chunks, err := LoadEntityRegionChunks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 || chunks[[2]int32{32, 0}][0]["marker"] != "moved" {
		t.Fatalf("rows %#v", chunks)
	}
}

func TestEntityRegionsNativeUnpaddedTail(t *testing.T) {
	dir := t.TempDir()
	const slot = 959
	source := [2]int32{-1, -3}
	row := map[string]any{"id": "minecraft:strider", "marker": "retained native row"}
	payload, err := encodeEntityChunk(source, []map[string]any{row}, RegionDeflate)
	if err != nil {
		t.Fatal(err)
	}
	frame := append([]byte{compressZlib}, payload...)
	raw := subsetTestAppendRecord(make([]byte, 2*regionSectors), slot, frame)
	const timestamp = 0x12345678
	binary.BigEndian.PutUint32(raw[regionSectors+slot*4:], timestamp)
	raw = raw[:2*regionSectors+4+len(frame)]
	path := filepath.Join(dir, "entities", "r.-1.-1.mca")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0644); err != nil {
		t.Fatal(err)
	}
	chunks, err := LoadEntityRegionChunks(dir)
	if err != nil || len(chunks) != 1 || len(chunks[source]) != 1 || chunks[source][0]["marker"] != row["marker"] {
		t.Fatalf("native unpadded tail read = %#v, error %v", chunks, err)
	}

	neighbor := [2]int32{-2, -3}
	if err := MergeEntityRegions(dir, RegionDeflate, map[[2]int32][]map[string]any{neighbor: {{"id": "minecraft:pig"}}}); err != nil {
		t.Fatal(err)
	}
	merged, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(subsetTestRecord(t, merged, slot), frame) || binary.BigEndian.Uint32(merged[regionSectors+slot*4:]) != timestamp {
		t.Fatal("merge changed the unselected native record or timestamp")
	}
}

func TestLoadEntityRegionRecordVersions(t *testing.T) {
	dir := t.TempDir()
	versions := map[int]byte{
		0: compressZlib,
		1: compressGzip,
		2: compressNone,
		3: compressLZ4,
		4: compressZlib | 0x80,
		5: compressLZ4 | 0x80,
		6: compressZlib,
		7: compressZlib | 0x80,
	}
	frames := make(map[int][]byte)
	for slot := range 7 {
		list := nbt.List{Elem: nbt.TagCompound}
		if slot < 6 {
			list.Items = []any{map[string]any{"id": "minecraft:pig", "marker": int32(slot)}}
		}
		root := map[string]any{"Position": []int32{120, -93}, "Entities": list}
		frames[slot] = regionTestFrame(t, versions[slot], root)
	}
	path := regionTestFile(t, dir, frames, versions)
	if err := os.Rename(filepath.Dir(path), filepath.Join(dir, "entities")); err != nil {
		t.Fatal(err)
	}
	chunks, err := LoadEntityRegionChunks(dir)
	if err != nil || len(chunks) != 7 {
		t.Fatalf("record versions returned %d physical chunks, error %v", len(chunks), err)
	}
	for slot := range int32(6) {
		list := chunks[[2]int32{slot, 0}]
		if len(list) != 1 || list[0]["marker"] != slot {
			t.Errorf("slot %d decoded as %#v", slot, list)
		}
	}
	if list, ok := chunks[[2]int32{6, 0}]; !ok || len(list) != 0 {
		t.Errorf("empty entity record = %#v, present=%t", list, ok)
	}
	if _, ok := chunks[[2]int32{7, 0}]; ok {
		t.Error("missing external side file established entity authority")
	}
}

func TestLoadEntityRegionRejectsPartialAuthority(t *testing.T) {
	for _, mode := range []string{"missing-list", "wrong-list", "invalid-location", "allocation-past-tail", "overlapping-sector", "truncated-length"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "entities", "r.0.0.mca")
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			root := map[string]any{"Position": []int32{0, 0}, "Entities": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"id": "minecraft:pig"}}}}
			if mode == "missing-list" {
				delete(root, "Entities")
			}
			if mode == "wrong-list" {
				root["Entities"] = nbt.List{Elem: nbt.TagString, Items: []any{"bad"}}
			}
			var buf bytes.Buffer
			if err := nbt.WriteNamed(&buf, "", root); err != nil {
				t.Fatal(err)
			}
			record := append([]byte{compressNone}, buf.Bytes()...)
			raw, _, err := encodeStoredRegion(map[int][]byte{0: record}, make([]byte, regionSectors))
			if err != nil {
				t.Fatal(err)
			}
			recordEnd := 2*regionSectors + 4 + len(record)
			switch mode {
			case "invalid-location":
				raw[2] = 1
				raw[3] = 0
			case "allocation-past-tail":
				raw[3] = 2
				raw = raw[:recordEnd]
			case "overlapping-sector":
				copy(raw[4:8], raw[:4])
			case "truncated-length":
				raw = raw[:recordEnd-1]
			}
			if err := os.WriteFile(path, raw, 0644); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadEntityRegionChunks(dir); err == nil {
				t.Fatal("accepted partial authority")
			}
		})
	}
}

func TestLoadEntityRegionPhysicalSourceAuthority(t *testing.T) {
	for _, name := range []string{"r.foo.0.mca", "r.0.bad.mca", "r.67108864.0.mca", "r.00.0.mca"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "entities", name)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, make([]byte, 8192), 0644); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadEntityRegionChunks(dir); err == nil {
				t.Fatal("malformed filename accepted")
			}
		})
	}
	dir := t.TempDir()
	// Deliberately discordant saved Position/Pos: the source is still the
	// physical slot (negative region, local chunk31), not an entity claim.
	payload, err := encodeEntityChunk([2]int32{123, 456}, []map[string]any{{"id": "minecraft:pig"}}, RegionDeflate)
	if err != nil {
		t.Fatal(err)
	}
	data, _, err := encodeStoredRegion(map[int][]byte{31: append([]byte{compressZlib}, payload...)}, make([]byte, 4096))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "entities", "r.-1.0.mca")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	chunks, err := LoadEntityRegionChunks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 1 || len(chunks[[2]int32{-1, 0}]) != 1 {
		t.Fatalf("physical ownership %#v", chunks)
	}
}

func TestEntityRegionsNativeEmptyFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "entities", "r.0.0.mca")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	chunks, err := LoadEntityRegionChunks(dir)
	if err != nil || len(chunks) != 0 {
		t.Fatalf("native zero-byte region: %#v %v", chunks, err)
	}
	if err := MergeEntityRegions(dir, RegionDeflate, map[[2]int32][]map[string]any{{0, 0}: nil}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() != 0 {
		t.Fatalf("empty selection changed zero-byte region: %v %v", info, err)
	}
	if err := MergeEntityRegions(dir, RegionDeflate, map[[2]int32][]map[string]any{{0, 0}: {{"id": "minecraft:pig", "sentinel": "new"}}}); err != nil {
		t.Fatal(err)
	}
	chunks, err = LoadEntityRegionChunks(dir)
	if err != nil || len(chunks) != 1 || chunks[[2]int32{0, 0}][0]["sentinel"] != "new" {
		t.Fatalf("first entity into native zero-byte file: %#v %v", chunks, err)
	}
}
