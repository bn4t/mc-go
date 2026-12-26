package server

import (
	"bytes"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestItemCustomNameModifiedUTF8(t *testing.T) {
	// NBT payloads measured from Java25 writeUTF and vanilla26.2's anvil.
	for _, tc := range []struct{ name, payload string }{
		{"A\x00B", "08000441c08042"},
		{"😀", "080006eda0bdedb880"},
	} {
		id, _ := world.ItemID("iron_pickaxe")
		it := ItemStack{ID: id, Count: 1, Name: tc.name}
		var b protocol.Buffer
		writeSlot(&b, it)
		r := protocol.NewPacketReader(b.Bytes())
		for _, want := range []int32{1, id, 1, 0, compCustomName} {
			got, err := r.VarInt()
			if err != nil || got != want {
				t.Fatalf("slot header got=%d err=%v want=%d", got, err, want)
			}
		}
		raw, err := r.Read(r.Remaining())
		if err != nil {
			t.Fatal(err)
		}
		want, _ := hex.DecodeString(tc.payload)
		if !bytes.Equal(raw, want) {
			t.Fatalf("%q payload=%x want=%x", tc.name, raw, want)
		}
		decoded, err := readSlot(protocol.NewPacketReader(b.Bytes()))
		if err != nil || decoded.Name != tc.name {
			t.Fatalf("roundtrip %q: %+v err=%v", tc.name, decoded, err)
		}
	}
}

func TestItemCustomNameRejectsInvalidPayload(t *testing.T) {
	for _, payload := range [][]byte{
		{nbt.TagInt, 0, 0, 0, 1},
		{nbt.TagCompound, nbt.TagString, 0, 1, 'x', 0, 3, 'a'}, // truncated string
	} {
		var it ItemStack
		if err := readSlotComponent(protocol.NewPacketReader(payload), &it, compCustomName); err == nil {
			t.Fatalf("accepted invalid component payload %x", payload)
		}
	}
	// Even direct component decoding must bound the tree before allocating it.
	var deep protocol.Buffer
	deep.Byte(nbt.TagCompound)
	for range 20 {
		deep.Byte(nbt.TagCompound)
		deep.UShort(1)
		deep.Byte('x')
	}
	for range 21 {
		deep.Byte(nbt.TagEnd)
	}
	var it ItemStack
	if err := readSlotComponent(protocol.NewPacketReader(deep.Bytes()), &it, compCustomName); err == nil {
		t.Fatal("accepted excessively nested custom name")
	}
	id, _ := world.ItemID("iron_pickaxe")
	for _, name := range []string{strings.Repeat("\x00", 32768), strings.Repeat("😀", 10923), "\xff"} {
		for _, version := range []int32{775, 776} {
			p, _ := javaProfileFor(version)
			var b protocol.Buffer
			if err := p.writeSlot(&b, ItemStack{ID: id, Count: 1, Name: name}); err == nil || len(b.Bytes()) != 0 {
				t.Fatalf("profile%d accepted invalid name: wrote=%d err=%v", version, len(b.Bytes()), err)
			}
			var inside [shulkerSlots]ItemStack
			inside[0] = ItemStack{ID: id, Count: 1, Name: name}
			if err := p.writeSlot(&b, ItemStack{ID: world.ItemIDs["shulker_box"], Count: 1, Contents: &inside}); err == nil || len(b.Bytes()) != 0 {
				t.Fatalf("profile%d accepted nested invalid name: wrote=%d err=%v", version, len(b.Bytes()), err)
			}
		}
	}
}

func TestItemStructuredNameSlotAndNativeNBT(t *testing.T) {
	id, _ := world.ItemID("cod_bucket")
	for _, want := range []any{
		"",
		`{"text":"literal"}`,
		map[string]any{"text": "123", "color": "blue", "bold": int8(1), "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "true", "italic": int8(1)}}}},
	} {
		original := ItemStack{ID: id, Count: 1}
		if !setItemCustomName(&original, want) {
			t.Fatalf("cannot represent %#v", want)
		}
		for _, version := range []int32{775, 776} {
			p, _ := javaProfileFor(version)
			var b protocol.Buffer
			if err := p.writeSlot(&b, original); err != nil {
				t.Fatalf("profile%d write: %v", version, err)
			}
			decoded, err := p.readSlot(protocol.NewPacketReader(b.Bytes()))
			if err != nil || decoded != original {
				t.Fatalf("profile%d slot=%+v want=%+v err=%v", version, decoded, original, err)
			}
			decoded, err = p.readUntrustedSlot(protocol.NewPacketReader(untrustedSlotForTest(t, p, original)))
			if err != nil || decoded != original {
				t.Fatalf("profile%d untrusted slot=%+v want=%+v err=%v", version, decoded, original, err)
			}
		}
		encoded := itemNBT(original)
		if got := itemComponentsNBT(original)["minecraft:custom_name"]; !reflect.DeepEqual(got, want) {
			t.Fatalf("native item component=%#v want=%#v", got, want)
		}
		if decoded := itemFromNBT(encoded); decoded != original {
			t.Fatalf("native item=%+v want=%+v", decoded, original)
		}
	}
	literal := ItemStack{ID: id, Count: 1, Name: `{text:Coral,color:blue}`}
	structured := literal
	structured.NameComp = true
	if literal.Stackable(structured) {
		t.Fatal("literal SNBT-looking text stacked with a structured component")
	}
}

func TestNamedSalmonBucketSizeSlotAndNativeNBT(t *testing.T) {
	id, _ := world.ItemID("salmon_bucket")
	for _, size := range []string{"", "small", "medium", "large"} {
		original := ItemStack{ID: id, Count: 1, SalmonSize: size, BucketEntity: "Health=2,NoAI=1"}
		if !setItemCustomName(&original, map[string]any{"text": "Tide", "color": "blue"}) {
			t.Fatal("cannot represent name")
		}
		for _, version := range []int32{775, 776} {
			p, _ := javaProfileFor(version)
			var b protocol.Buffer
			if err := p.writeSlot(&b, original); err != nil {
				t.Fatalf("size=%q profile%d write: %v", size, version, err)
			}
			decoded, err := p.readSlot(protocol.NewPacketReader(b.Bytes()))
			if err != nil || decoded != original {
				t.Fatalf("size=%q profile%d slot=%+v err=%v", size, version, decoded, err)
			}
			decoded, err = p.readUntrustedSlot(protocol.NewPacketReader(untrustedSlotForTest(t, p, original)))
			if err != nil || decoded != original {
				t.Fatalf("size=%q profile%d untrusted=%+v err=%v", size, version, decoded, err)
			}
		}
		components := itemComponentsNBT(original)
		value, present := components["minecraft:salmon/size"]
		if present != (size != "") || (present && value != size) {
			t.Fatalf("size=%q saved component=%#v present=%t", size, value, present)
		}
		want := original
		if size != "" {
			want.patchOrder = "\x06\x57\x3b"
		}
		if decoded := itemFromNBT(itemNBT(original)); decoded != want {
			t.Fatalf("size=%q native item=%+v want=%+v", size, decoded, want)
		}
		other := original
		other.SalmonSize = "small"
		if original.Stackable(other) != (size == "small") {
			t.Fatalf("size=%q has wrong stack compatibility", size)
		}
	}
}

func TestNamedAxolotlBucketVariantSlotAndNativeNBT(t *testing.T) {
	id, _ := world.ItemID("axolotl_bucket")
	for _, variant := range []string{"", "lucy", "wild", "gold", "cyan", "blue"} {
		original := ItemStack{ID: id, Count: 1, AxolotlVariant: variant, BucketEntity: "Health=2,NoAI=1"}
		if !setItemCustomName(&original, map[string]any{"text": "Tide", "color": "blue"}) {
			t.Fatal("cannot represent name")
		}
		for _, version := range []int32{775, 776} {
			p, _ := javaProfileFor(version)
			var b protocol.Buffer
			if err := p.writeSlot(&b, original); err != nil {
				t.Fatalf("variant=%q profile%d write: %v", variant, version, err)
			}
			decoded, err := p.readSlot(protocol.NewPacketReader(b.Bytes()))
			if err != nil || decoded != original {
				t.Fatalf("variant=%q profile%d slot=%+v err=%v", variant, version, decoded, err)
			}
			decoded, err = p.readUntrustedSlot(protocol.NewPacketReader(untrustedSlotForTest(t, p, original)))
			if err != nil || decoded != original {
				t.Fatalf("variant=%q profile%d untrusted=%+v err=%v", variant, version, decoded, err)
			}
		}
		value, present := itemComponentsNBT(original)["minecraft:axolotl/variant"]
		if present != (variant != "") || (present && value != variant) {
			t.Fatalf("variant=%q saved component=%#v present=%t", variant, value, present)
		}
		want := original
		if variant != "" {
			want.patchOrder = "\x06\x69\x3b"
		}
		if decoded := itemFromNBT(itemNBT(original)); decoded != want {
			t.Fatalf("variant=%q native item=%+v want=%+v", variant, decoded, want)
		}
		other := original
		other.AxolotlVariant = "lucy"
		if original.Stackable(other) != (variant == "lucy") {
			t.Fatalf("variant=%q has wrong stack compatibility", variant)
		}
	}
}

func TestNamedTropicalBucketComponentsSlotAndNativeNBT(t *testing.T) {
	id, _ := world.ItemID("tropical_fish_bucket")
	cases := []ItemStack{
		{ID: id, Count: 1},
		{ID: id, Count: 1, TropicalPattern: "kob"},
		{ID: id, Count: 1, TropicalBaseColor: "white"},
		{ID: id, Count: 1, TropicalPatternColor: "white"},
	}
	for _, pattern := range tropicalPatterns {
		cases = append(cases, ItemStack{ID: id, Count: 1, TropicalPattern: pattern, TropicalBaseColor: "red", TropicalPatternColor: "blue"})
	}
	for _, color := range dyeColorName {
		cases = append(cases, ItemStack{ID: id, Count: 1, TropicalPattern: "clayfish", TropicalBaseColor: color, TropicalPatternColor: color})
	}
	for _, original := range cases {
		original.BucketEntity = "Health=2,NoAI=1"
		if !setItemCustomName(&original, map[string]any{"text": "Tide", "color": "blue"}) {
			t.Fatal("cannot represent name")
		}
		for _, version := range []int32{775, 776} {
			p, _ := javaProfileFor(version)
			var b protocol.Buffer
			if err := p.writeSlot(&b, original); err != nil {
				t.Fatalf("stack=%+v profile%d write: %v", original, version, err)
			}
			decoded, err := p.readSlot(protocol.NewPacketReader(b.Bytes()))
			if err != nil || decoded != original {
				t.Fatalf("profile%d slot=%+v want=%+v err=%v", version, decoded, original, err)
			}
			decoded, err = p.readUntrustedSlot(protocol.NewPacketReader(untrustedSlotForTest(t, p, original)))
			if err != nil || decoded != original {
				t.Fatalf("profile%d untrusted=%+v want=%+v err=%v", version, decoded, original, err)
			}
		}
		components := itemComponentsNBT(original)
		for _, field := range []struct{ key, want string }{
			{"minecraft:tropical_fish/pattern", original.TropicalPattern},
			{"minecraft:tropical_fish/base_color", original.TropicalBaseColor},
			{"minecraft:tropical_fish/pattern_color", original.TropicalPatternColor},
		} {
			value, present := components[field.key]
			if present != (field.want != "") || (present && value != field.want) {
				t.Fatalf("%s=%#v present=%t, want %q", field.key, value, present, field.want)
			}
		}
		want := original
		if original.TropicalPatternColor != "" {
			want.patchOrder += "\x5b"
		}
		if original.TropicalBaseColor != "" {
			want.patchOrder += "\x5a"
		}
		if want.patchOrder != "" || original.TropicalPattern != "" {
			want.patchOrder += "\x06"
			if original.TropicalPattern != "" {
				want.patchOrder += "\x59"
			}
			want.patchOrder += "\x3b"
		}
		if decoded := itemFromNBT(itemNBT(original)); decoded != want {
			t.Fatalf("native item=%+v want=%+v", decoded, want)
		}
		other := original
		other.TropicalPatternColor = "white"
		if original.Stackable(other) != (original.TropicalPatternColor == "white") {
			t.Fatalf("stack has wrong component compatibility: %+v", original)
		}
	}
}

func TestNamedTadpoleBucketAgeLockSlotAndNativeNBT(t *testing.T) {
	id, _ := world.ItemID("tadpole_bucket")
	for _, lock := range []string{"", ",AgeLocked=0", ",AgeLocked=1"} {
		data := "Age=120" + lock + ",Health=2"
		original := ItemStack{ID: id, Count: 1, BucketEntity: data}
		if !setItemCustomName(&original, map[string]any{"text": "Tide", "color": "blue"}) {
			t.Fatal("cannot represent name")
		}
		for _, version := range []int32{775, 776} {
			p, _ := javaProfileFor(version)
			var b protocol.Buffer
			if err := p.writeSlot(&b, original); err != nil {
				t.Fatalf("lock=%q profile%d write: %v", lock, version, err)
			}
			decoded, err := p.readSlot(protocol.NewPacketReader(b.Bytes()))
			if err != nil || decoded != original {
				t.Fatalf("lock=%q profile%d slot=%+v err=%v", lock, version, decoded, err)
			}
			decoded, err = p.readUntrustedSlot(protocol.NewPacketReader(untrustedSlotForTest(t, p, original)))
			if err != nil || decoded != original {
				t.Fatalf("lock=%q profile%d untrusted=%+v err=%v", lock, version, decoded, err)
			}
		}
		component := itemComponentsNBT(original)["minecraft:bucket_entity_data"].(map[string]any)
		value, present := component["AgeLocked"]
		if present != (lock != "") || (present && value != int8(lock[len(lock)-1]-'0')) {
			t.Fatalf("lock=%q saved component=%#v present=%t", lock, value, present)
		}
		if decoded := itemFromNBT(itemNBT(original)); decoded != original {
			t.Fatalf("lock=%q native item=%+v want=%+v", lock, decoded, original)
		}
		other := original
		other.BucketEntity = "Age=120,AgeLocked=0,Health=2"
		if original.Stackable(other) != (lock == ",AgeLocked=0") {
			t.Fatalf("lock=%q has wrong stack compatibility", lock)
		}
	}
}

func TestItemCustomNameSequence(t *testing.T) {
	// Full 26.2 pick slots with a style on the root and a nested sibling.
	for _, tc := range []struct {
		block, pattern string
		name           any
		slot           string
	}{
		{"pink_banner", "base:green", map[string]any{"text": "Label", "italic": int8(0), "bold": int8(1)}, "01960a02004801010d060a0800047465787400054c6162656c010004626f6c64010100066974616c69630000"},
		{"purple_banner", "globe:gray", map[string]any{"text": "Flag", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": " two", "bold": int8(1)}}}}, "019a0a020048010e07060a09000565787472610a000000010800047465787400042074776f010004626f6c640100080004746578740004466c616700"},
	} {
		it := ItemStack{ID: world.ItemIDs[tc.block], Count: 1, BannerPatterns: tc.pattern}
		if !setItemCustomName(&it, tc.name) {
			t.Fatal("name rejected")
		}
		it.rememberComponentKeys([]string{"banner_patterns", "custom_name"})
		var b protocol.Buffer
		writeSlot(&b, it)
		if got := hex.EncodeToString(b.Bytes()); got != tc.slot {
			t.Fatalf("%s got %s want %s", tc.block, got, tc.slot)
		}
	}
}
