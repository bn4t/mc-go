package server

import (
	"bytes"
	"mc-go/internal/nbt"
	"mc-go/internal/world"
	"reflect"
	"testing"
)

func TestBeaconBlockEntityFields(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: 4, Z: 8}
	state, _ := world.BlockState("beacon")
	d.w.SetBlock(pos, state)
	fields := map[string]any{
		"id": "minecraft:beacon", "x": int32(8), "y": int32(4), "z": int32(8), "Levels": int32(4),
		"CustomName": "Lamp", "primary_effect": "regeneration", "secondary_effect": "minecraft:speed",
		"Items": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"id": "minecraft:diamond", "count": int32(1), "Slot": int8(0)}}},
	}
	s.restoreBlockEntity(d, fields)
	be := d.beacons[pos]
	if be == nil || be.levels != 0 || be.primary != "regeneration" || be.secondary != "speed" {
		t.Fatalf("cold beacon %+v", be)
	}
	if c := s.containerAt(d, pos); c == nil || !c.slots[0].Empty() {
		t.Fatal("loaded a payment from disk")
	}
	if _, generic := d.genericBE[pos]; generic {
		t.Fatal("duplicate generic beacon")
	}
	be.levels = 3
	check := func(primary, secondary, title string) {
		t.Helper()
		expected := map[string]any{"Levels": int32(3)}
		if title != "" {
			expected["CustomName"] = title
		}
		if primary != "" {
			expected["primary_effect"] = "minecraft:" + primary
		}
		if secondary != "" {
			expected["secondary_effect"] = "minecraft:" + secondary
		}
		assertPayload := func(label string, b []byte) {
			t.Helper()
			r := bytes.NewReader(b)
			m, err := nbt.ReadUnnamed(r)
			if err != nil || r.Len() != 0 || !reflect.DeepEqual(m, expected) {
				t.Fatalf("%s fields %#v error %v want %#v", label, m, err, expected)
			}
		}
		spec, packet, ok := s.blockEntityUpdateAt(d, pos)
		if !ok || spec.id != 15 {
			t.Fatal("missing beacon update")
		}
		assertPayload("update", packet)
		count := 0
		for _, entry := range s.chunkClientBlockEntities(d, 0, 0) {
			if entry.pos == pos {
				count++
				assertPayload("chunk", entry.nbt)
			}
		}
		if count != 1 {
			t.Fatalf("%d client entries", count)
		}
		expected["components"] = map[string]any{}
		tag, err := s.blockQueryTag(d, pos)
		if err != nil {
			t.Fatal(err)
		}
		assertPayload("query", tag)
		for _, key := range []string{"id", "x", "y", "z"} {
			expected[key] = fields[key]
		}
		expected["keepPacked"] = int8(0)
		if got, ok := s.blockEntitySaveMap(d, pos); !ok || !reflect.DeepEqual(got, expected) {
			t.Fatalf("save map %#v want %#v", got, expected)
		}
		count = 0
		for _, entry := range s.chunkBlockEntities(d, 0, 0) {
			if entry["id"] == "minecraft:beacon" {
				count++
				if !reflect.DeepEqual(entry, expected) {
					t.Fatalf("disk %#v want %#v", entry, expected)
				}
			}
		}
		if count != 1 {
			t.Fatalf("%d disk entries", count)
		}
	}
	check("regeneration", "speed", "Lamp")
	fields["primary_effect"] = "other:haste"
	fields["secondary_effect"] = "minecraft:poison"
	delete(fields, "CustomName")
	s.restoreBlockEntity(d, fields)
	if d.beacons[pos] != be {
		t.Fatal("live edit replaced scanner")
	}
	check("", "", "")
	d.w.SetBlock(pos, world.Air)
	s.syncBeacon(d, pos, world.Air)
	s.restoreBlockEntity(d, fields)
	if d.beacons[pos] != nil {
		t.Fatal("stale record reinstalled beacon on air")
	}
}
