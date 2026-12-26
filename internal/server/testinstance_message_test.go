package server

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"mc-go/internal/nbt"
)

func TestTestInstanceErrorMessages(t *testing.T) {
	list := func(items ...any) nbt.List { return nbt.List{Elem: nbt.TagCompound, Items: items} }
	wrap := func(text string) any { return map[string]any{"": text} }
	plain := func(text string) any { return map[string]any{"text": text} }
	siblings := nbt.List{Elem: nbt.TagString, Items: []any{"second", "third"}}
	styled := map[string]any{"text": "last", "bold": int8(1)}
	rows := []struct{ raw, want any }{
		{nbt.List{Elem: nbt.TagString, Items: []any{"first", "second", "third"}}, map[string]any{"text": "first", "extra": siblings}},
		{list(map[string]any{"text": "base", "extra": siblings}, map[string]any{"bold": int32(-3), "text": "last", "unused": "drop"}, plain("after")), map[string]any{"text": "base", "extra": list(wrap("second"), wrap("third"), styled, wrap("after"))}},
		{map[string]any{"text": "T", "type": "translatable", "translate": "K", "with": list(map[string]any{"": int32(7)}, plain("a"))}, map[string]any{"translate": "K", "with": list(map[string]any{"": int32(7)}, wrap("a"))}},
		{map[string]any{"type": "object", "object": "atlas", "sprite": "icon", "atlas": "blocks"}, map[string]any{"sprite": "minecraft:icon"}},
		{map[string]any{"score": map[string]any{"name": "@s", "objective": "points", "value": "n"}}, map[string]any{"score": map[string]any{"name": "@s", "objective": "points"}}},
		{map[string]any{"text": "foo", "hover_event": map[string]any{"action": "show_item", "id": "paper", "components": map[string]any{"custom_name": plain("x")}}}, map[string]any{"text": "foo", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:paper", "components": map[string]any{"minecraft:custom_name": "x"}}}},
	}
	for i, row := range rows {
		before := cloneNBTValue(row.raw)
		got, ok := testInstanceComponent(row.raw)
		if !ok || !reflect.DeepEqual(got, row.want) || !reflect.DeepEqual(before, row.raw) {
			t.Fatalf("case %d got %#v, valid %t, input %#v", i, got, ok, row.raw)
		}
		record := testInstanceData{test: "test:a", errorMessage: got}.native()
		var buf bytes.Buffer
		if err := nbt.WriteUnnamed(&buf, record); err != nil {
			t.Fatalf("case %d encode %v", i, err)
		}
		stored, err := nbt.ReadUnnamed(&buf)
		loaded, ok := testInstanceDataFromNative(stored)
		if err != nil || !ok || !reflect.DeepEqual(loaded.native(), record) {
			t.Fatalf("case %d round trip %#v, %v", i, loaded, err)
		}
	}
	for _, bad := range []any{
		nbt.List{}, list(plain("ok"), map[string]any{}), map[string]any{"text": "x", "extra": list(map[string]any{"text": false})},
		map[string]any{"type": "unknown", "text": "x"}, map[string]any{"score": map[string]any{"name": "@s"}},
		map[string]any{"selector": "@invalid"}, map[string]any{"nbt": "A", "block": "0  1 2"},
		map[string]any{"player": map[string]any{"id": []int32{1}}}, map[string]any{"player": "bad name"},
		map[string]any{"text": "t", "click_event": map[string]any{"action": "run_command", "command": "x\ny"}},
		map[string]any{"text": "t", "hover_event": map[string]any{"action": "show_item", "id": "stick", "components": map[string]any{"custom_name": "one", "minecraft:custom_name": "two"}}},
	} {
		if v, ok := testInstanceComponent(bad); ok {
			t.Fatalf("bad message %#v accepted as %#v", bad, v)
		}
	}
	// A property map decodes even when its canonical list cannot be saved.
	key := strings.Repeat("a", 65)
	badMap := map[string]any{"player": map[string]any{"properties": map[string]any{key: nbt.List{Elem: nbt.TagString, Items: []any{"value"}}}}}
	msg, ok := testInstanceComponent(badMap)
	if !ok {
		t.Fatal("map input rejected")
	}
	g := &genericBlockEntity{id: testInstanceBlockEntityID, fields: map[string]any{"data": testInstanceData{errorMessage: msg}.native()}}
	if _, present := testInstanceSavedFields(g.fields, g)["data"]; present {
		t.Fatal("unencodable data persisted")
	}
	g.fields["data"] = testInstanceData{errorMessage: "repaired"}.native()
	if !reflect.DeepEqual(testInstanceSavedFields(g.fields, g), g.fields) {
		t.Fatal("repair did not restore the controller")
	}
}
