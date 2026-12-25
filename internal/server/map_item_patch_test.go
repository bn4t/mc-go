package server

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestExplorerMapItemPatch(t *testing.T) {
	// Complete slot from an official savanna village offer.
	wire, err := hex.DecodeString("01ed0804002e002f0a0a00012b050008726f746174696f6e4334000006000178c0908000000000000600017ac0988000000000000800047479706500196d696e6563726166743a76696c6c6167655f736176616e6e6100002d00999999090a0800097472616e736c617465001a66696c6c65645f6d61702e76696c6c6167655f736176616e6e6100")
	if err != nil {
		t.Fatal(err)
	}
	r := protocol.NewPacketReader(wire)
	item, err := readCanonicalSlot(r, 0)
	if err != nil || r.Remaining() != 0 {
		t.Fatalf("decode %v, %d bytes left", err, r.Remaining())
	}
	command, _, ok := parseItemPatch(`map_id=0,map_decorations={"+":{type:"minecraft:village_savanna",x:-1056.0d,z:-1568.0d,rotation:180.0f}},map_color=10066329,item_name={translate:"filled_map.village_savanna"}`, 0)
	command.ID, command.Count = world.ItemIDs["filled_map"], 1
	if !ok || command != item {
		t.Fatalf("parse=%t patch=%+v wire=%+v", ok, command.MapPatch, item.MapPatch)
	}
	var b protocol.Buffer
	writeSlot(&b, command)
	if !bytes.Equal(wire, b.Bytes()) {
		t.Errorf("slot %x want %x", b.Bytes(), wire)
	}
	components := map[string]any{
		"minecraft:map_id":          int32(0),
		"minecraft:map_color":       int32(10066329),
		"minecraft:map_decorations": map[string]any{"+": map[string]any{"type": "minecraft:village_savanna", "rotation": float32(180), "x": float64(-1056), "z": float64(-1568)}},
		"minecraft:item_name":       map[string]any{"translate": "filled_map.village_savanna"},
	}
	// The same map patch is checked as a typed, order-independent set on clicks.
	prediction := hashedSlotPrediction{present: true, id: item.ID, count: item.Count, hasPatch: true, checksums: []slotComponentChecksum{
		{compItemName, 341573858}, {compMapColor, 1022704189}, {compMapID, 2148892068}, {compMapDecorations, 4214318656},
	}}
	if !prediction.matches(item) {
		t.Error("complete prediction rejected")
	}
	for i, c := range prediction.checksums {
		prediction.checksums[i].value++
		if prediction.matches(item) {
			t.Errorf("accepted wrong checksum for %d", c.kind)
		}
		prediction.checksums[i] = c
		missing := prediction
		missing.checksums = append(append([]slotComponentChecksum{}, prediction.checksums[:i]...), prediction.checksums[i+1:]...)
		if missing.matches(item) {
			t.Errorf("accepted missing checksum for %d", c.kind)
		}
	}
	if got := itemComponentsNBT(item); !reflect.DeepEqual(got, components) {
		t.Fatalf("saved %#v", got)
	}
	restored := itemFromNBT(itemNBT(item))
	if !item.Stackable(restored) || !reflect.DeepEqual(itemComponentsNBT(restored), components) {
		t.Fatalf("native round trip %#v", itemComponentsNBT(restored))
	}
	raw, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	var compact ItemStack
	if err := json.Unmarshal(raw, &compact); err != nil || compact != item {
		t.Fatalf("compact round trip: %v, %s", err, raw)
	}
	for _, key := range []string{"minecraft:map_id", "minecraft:map_color", "minecraft:item_name", "minecraft:map_decorations"} {
		patch := itemComponentsNBT(item)
		delete(patch, key)
		other := modeledItemComponents(ItemStack{ID: item.ID, Count: item.Count}, patch)
		if item.Stackable(other) || other.Stackable(item) {
			t.Errorf("merged after dropping %s", key)
		}
	}
}

func TestEmptyMapDecorationDefaults(t *testing.T) {
	for _, name := range []string{"filled_map", "paper"} {
		patch, _, ok := parseItemPatch("map_color=0,map_decorations={}", 0)
		if !ok {
			t.Fatal("empty decorations rejected")
		}
		patch.ID, patch.Count = world.ItemIDs[name], 1
		patch.normalizeMapDecorations()
		c := itemComponentsNBT(patch)
		_, has := c["minecraft:map_decorations"]
		if has != (name == "paper") || c["minecraft:map_color"] != int32(0) {
			t.Errorf("%s components %v", name, c)
		}
	}
}

func TestMapDecorationTypes(t *testing.T) {
	it, _, ok := parseItemPatch(`map_color=0,map_decorations={home:{type:"mansion",x:-3,z:40,rotation:90}}`, 0)
	if !ok || !it.MapPatch.ColorSet || it.MapPatch.Color != 0 {
		t.Fatal("missing explicit black")
	}
	got := it.MapPatch.Decorations.compound()["home"]
	if !reflect.DeepEqual(got, map[string]any{"type": "minecraft:mansion", "x": float64(-3), "z": float64(40), "rotation": float32(90)}) {
		t.Fatalf("decoration %#v", got)
	}
	for _, part := range []string{
		`map_decorations={home:{type:missing,x:1,z:2,rotation:90}}`,
		`map_decorations={home:{type:mansion,x:1,z:2}}`,
		`map_decorations={home:{type:mansion,x:no,z:2,rotation:90}}`,
		`map_decorations=[]`,
		`item_name={translate:"filled_map.monument",extra:["x"]}`,
	} {
		if _, _, ok := parseItemPatch(part, 0); ok {
			t.Errorf("accepted %s", part)
		}
	}
}
