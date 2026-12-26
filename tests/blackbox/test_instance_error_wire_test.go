//go:build blackbox

package blackbox

import (
	"fmt"
	"strings"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

type controllerErrorCase struct {
	wire, want any
}

func controllerErrorCases() []controllerErrorCase {
	keep := func(raw any) controllerErrorCase { return controllerErrorCase{raw, raw} }
	reject := func(raw any) controllerErrorCase { return controllerErrorCase{raw, nil} }
	rewrite := func(raw, want any) controllerErrorCase { return controllerErrorCase{raw, want} }
	list := func(vals ...any) nbt.List { return nbt.List{Elem: nbt.TagCompound, Items: vals} }
	sample := func(k string, v any) any { return map[string]any{"text": "sample", k: v} }
	rows := []controllerErrorCase{
		reject(int8(1)),
		reject(int32(5)),
		reject(float32(0.8)),
		reject([]int32{1, 2}),
		reject(nbt.List{Elem: nbt.TagEnd}),
		rewrite(nbt.List{Elem: nbt.TagString, Items: []any{"first"}}, "first"),
		rewrite(nbt.List{Elem: nbt.TagString, Items: []any{"one", "two"}}, map[string]any{"text": "one", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"two"}}}),
		rewrite(nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "alpha"}, map[string]any{"text": "beta", "bold": int8(1)}}}, map[string]any{"text": "alpha", "extra": list(map[string]any{"text": "beta", "bold": int8(1)})}),
		reject(nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{}, map[string]any{"text": "second"}}}),
		reject(map[string]any{}),
		reject(map[string]any{"unrecognized": "x"}),
		reject(map[string]any{"text": int32(4)}),
		rewrite(map[string]any{"text": "sample", "unknown": "x"}, "sample"),
		reject(map[string]any{"text": "sample", "extra": nbt.List{Elem: nbt.TagEnd}}),
		reject(map[string]any{"text": "sample", "extra": "x"}),
		keep(map[string]any{"text": "sample", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"child"}}}),
		reject(map[string]any{"text": "sample", "color": "bogus"}),
		reject(map[string]any{"text": "sample", "color": "Red"}),
		rewrite(map[string]any{"text": "sample", "color": "#aabbcc"}, sample("color", "#AABBCC")),
		reject(map[string]any{"text": "sample", "color": int32(3)}),
		rewrite(map[string]any{"text": "sample", "bold": int32(7), "obfuscated": int8(-2), "underlined": int32(0)}, map[string]any{"text": "sample", "bold": int8(1), "obfuscated": int8(1), "underlined": int8(0)}),
		reject(map[string]any{"text": "sample", "bold": "true"}),
		keep(map[string]any{"text": "sample", "italic": int8(0)}),
		rewrite(map[string]any{"text": "sample", "font": "abc"}, sample("font", "minecraft:abc")),
		reject(map[string]any{"text": "sample", "font": "Invalid X"}),
		keep(map[string]any{"text": "sample", "shadow_color": int32(181810)}),
		rewrite(map[string]any{"text": "sample", "shadow_color": nbt.List{Elem: nbt.TagFloat, Items: []any{float32(1), float32(0), float32(0.5), float32(1)}}}, sample("shadow_color", int32(-65409))),
		keep(map[string]any{"text": "sample", "insertion": "tip"}),
		rewrite(map[string]any{"text": "sample", "translate": "translated", "fallback": "fallback", "with": nbt.List{Elem: nbt.TagString, Items: []any{"arg"}}}, "sample"),
		keep(map[string]any{"translate": "commands.list.players", "fallback": "none"}),
		rewrite(map[string]any{"translate": "hello", "with": nbt.List{Elem: nbt.TagEnd}}, map[string]any{"translate": "hello"}),
		keep(map[string]any{"translate": "hello", "with": nbt.List{Elem: nbt.TagInt, Items: []any{int32(1), int32(5)}}}),
		rewrite(map[string]any{"translate": "hello", "with": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "item"}, map[string]any{"text": "item2", "color": "blue"}}}}, map[string]any{"translate": "hello", "with": list(map[string]any{"": "item"}, map[string]any{"text": "item2", "color": "blue"})}),
		reject(map[string]any{"translate": "hello", "with": int32(5)}),
		keep(map[string]any{"keybind": "key.jump"}),
		keep(map[string]any{"selector": "@s"}),
		reject(map[string]any{"selector": "@bad"}),
		rewrite(map[string]any{"selector": "@e", "separator": map[string]any{"text": "|"}}, map[string]any{"selector": "@e", "separator": "|"}),
		reject(map[string]any{"score": map[string]any{}}),
		keep(map[string]any{"score": map[string]any{"name": "*", "objective": "score"}}),
		rewrite(map[string]any{"score": map[string]any{"name": "Player", "objective": "obj", "value": "forced"}}, map[string]any{"score": map[string]any{"name": "Player", "objective": "obj"}}),
		reject(map[string]any{"nbt": "Health"}),
		keep(map[string]any{"nbt": "Health", "entity": "@s"}),
		rewrite(map[string]any{"nbt": "Inventory", "storage": "test", "interpret": int8(0)}, map[string]any{"nbt": "Inventory", "storage": "minecraft:test"}),
		keep(map[string]any{"nbt": "Foo", "block": "~ ~1 ~"}),
		rewrite(map[string]any{"text": "typed", "type": "text"}, "typed"),
		reject(map[string]any{"text": "typed", "type": "minecraft:text"}),
		reject(map[string]any{"text": "typed", "type": "bogus"}),
		rewrite(map[string]any{"text": "sample", "hover_event": map[string]any{"action": "show_text", "value": map[string]any{"text": "foo"}}}, sample("hover_event", map[string]any{"action": "show_text", "value": "foo"})),
		keep(map[string]any{"text": "sample", "click_event": map[string]any{"action": "copy_to_clipboard", "value": "copy"}}),
		reject(map[string]any{"text": "sample", "click_event": map[string]any{"action": "invalid", "value": "ignored"}}),
		reject(map[string]any{"text": "sample", "click_event": map[string]any{"action": "open_file", "path": "name"}}),
		rewrite(map[string]any{"text": "sample", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "sub", "unrecognized": int32(1)}}}}, sample("extra", nbt.List{Elem: nbt.TagString, Items: []any{"sub"}})),
		keep(map[string]any{"text": "sample", "bold": int8(1), "italic": int8(0), "strikethrough": int8(1), "obfuscated": int8(1), "underlined": int8(1), "color": "gold"}),
		keep("final"),
	}
	sample = func(k string, v any) any { return map[string]any{"text": "X", k: v} }
	click := func(action, key string, value any) any {
		return sample("click_event", map[string]any{"action": action, key: value})
	}
	event := func(action, key string, value any) any {
		return sample("click_event", map[string]any{"action": action, key: value, "unused": "?"})
	}
	rows = append(rows,
		rewrite(map[string]any{"type": "translatable", "translate": "demo.name", "text": "x"}, map[string]any{"translate": "demo.name"}),
		reject(map[string]any{"type": "translate", "translate": "demo.name"}),
		reject(map[string]any{"type": "text", "translate": "demo.name"}),
		rewrite(map[string]any{"type": "keybind", "keybind": "test"}, map[string]any{"keybind": "test"}),
		rewrite(map[string]any{"type": "score", "score": map[string]any{"name": "@s", "objective": "obj"}}, map[string]any{"score": map[string]any{"name": "@s", "objective": "obj"}}),
		rewrite(map[string]any{"type": "selector", "selector": "@a"}, map[string]any{"selector": "@a"}),
		rewrite(map[string]any{"type": "nbt", "nbt": "Foo", "storage": "demo:box"}, map[string]any{"nbt": "Foo", "storage": "demo:box"}),
		rewrite(map[string]any{"text": int32(2), "translate": "other"}, map[string]any{"translate": "other"}),
		reject(map[string]any{"type": int8(1), "text": "X"}),
		rewrite(map[string]any{"translate": "demo.name", "fallback": int32(3)}, map[string]any{"translate": "demo.name"}),
		keep(map[string]any{"translate": "demo.name", "with": nbt.List{Elem: nbt.TagByte, Items: []any{int8(1), int8(0)}}}),
		keep(map[string]any{"translate": "demo.name", "with": nbt.List{Elem: nbt.TagDouble, Items: []any{0.345, 8.5}}}),
		rewrite(map[string]any{"translate": "demo.name", "with": list(map[string]any{"": int32(1)}, map[string]any{"text": "item"})}, map[string]any{"translate": "demo.name", "with": list(map[string]any{"": int32(1)}, map[string]any{"": "item"})}),
		keep(map[string]any{"selector": "Player"}),
		keep(map[string]any{"selector": "@a[limit=1]"}),
		reject(map[string]any{"selector": "@s", "separator": map[string]any{}}),
		keep(map[string]any{"score": map[string]any{"name": "@unknown", "objective": "obj"}}),
		reject(map[string]any{"nbt": "Items[", "storage": "demo:state"}),
		reject(map[string]any{"nbt": "Items", "storage": "Bad name"}),
		keep(map[string]any{"nbt": "Foo", "entity": "Player"}),
		reject(map[string]any{"nbt": "Foo", "block": "x"}),
		rewrite(map[string]any{"nbt": "Text", "block": "~ ~ ~", "interpret": int32(2), "separator": map[string]any{}}, map[string]any{"nbt": "Text", "block": "~ ~ ~", "interpret": int8(1)}),
		rewrite(map[string]any{"nbt": "Text", "block": "~ ~ ~", "entity": "@e", "storage": "demo"}, map[string]any{"nbt": "Text", "entity": "@e"}),
		reject(sample("insertion", int32(1))),
		rewrite(sample("font", ""), sample("font", "minecraft:")),
		reject(sample("shadow_color", nbt.List{Elem: nbt.TagFloat, Items: []any{float32(1)}})),
		keep(sample("extra", list(map[string]any{"": "a"}, map[string]any{"text": "b", "color": "blue"}))),
		reject(sample("extra", list(map[string]any{}))),
		reject(sample("hover_event", map[string]any{"action": "wrong", "value": "x"})),
		reject(sample("hover_event", map[string]any{"action": "show_text"})),
		rewrite(sample("hover_event", map[string]any{"action": "show_text", "value": map[string]any{"text": "foo", "foo": "bar"}, "discard": "unknown"}), sample("hover_event", map[string]any{"action": "show_text", "value": "foo"})),
		rewrite(sample("hover_event", map[string]any{"action": "show_item", "id": "stone", "count": int32(1)}), sample("hover_event", map[string]any{"action": "show_item", "id": "minecraft:stone"})),
		reject(sample("hover_event", map[string]any{"action": "show_item", "id": "demo:invalid"})),
		rewrite(sample("hover_event", map[string]any{"action": "show_entity", "id": "cow", "uuid": "ba136bee-272a-46d9-a54a-663ddb1c2122"}), sample("hover_event", map[string]any{"action": "show_entity", "id": "minecraft:cow", "uuid": []int32{-1173132306, 657082073, -1521850819, -618913502}})),
		rewrite(event("copy_to_clipboard", "value", "sample"), click("copy_to_clipboard", "value", "sample")),
		reject(event("copy_to_clipboard", "value", int32(2))),
		rewrite(event("run_command", "command", "/list"), click("run_command", "command", "/list")),
		rewrite(event("run_command", "command", "test"), click("run_command", "command", "test")),
		rewrite(event("suggest_command", "command", "/help"), click("suggest_command", "command", "/help")),
		reject(event("run_command", "value", "/help")),
		rewrite(event("change_page", "page", int32(3)), click("change_page", "page", int32(3))),
		reject(event("change_page", "page", int32(-2))),
		rewrite(event("open_url", "url", "https://example.org"), click("open_url", "url", "https://example.org")),
		reject(event("open_url", "url", "testing")),
		rewrite(event("custom", "id", "demo"), click("custom", "id", "minecraft:demo")),
		reject(event("custom", "id", "EXAMPLE")),
		reject(sample("click_event", int32(1))),
		reject(sample("color", "reset")),
		rewrite(sample("color", "#12"), sample("color", "#000012")),
		rewrite(sample("bold", int32(256)), sample("bold", int8(1))),
		rewrite(sample("italic", float32(0.7)), sample("italic", int8(1))),
		rewrite(map[string]any{"text": "X", "strikethrough": int8(1), "obfuscated": int8(1), "shadow_color": int32(123), "color": "dark_aqua", "font": "font", "bold": int8(1), "insertion": "hi", "italic": int8(1), "underlined": int8(0)}, map[string]any{"text": "X", "strikethrough": int8(1), "obfuscated": int8(1), "shadow_color": int32(123), "color": "dark_aqua", "font": "minecraft:font", "bold": int8(1), "insertion": "hi", "italic": int8(1), "underlined": int8(0)}),
		rewrite(list(map[string]any{"": "first"}, map[string]any{"text": "second", "color": "blue"}, map[string]any{"": "third"}), map[string]any{"text": "first", "extra": list(map[string]any{"text": "second", "color": "blue"}, map[string]any{"": "third"})}),
		rewrite(map[string]any{"text": "X", "selector": "@s", "separator": "test", "interpret": int8(1)}, "X"),
	)
	{
		hover := func(object map[string]any) any { return map[string]any{"text": "X", "hover_event": object} }
		click := func(object map[string]any) any { return map[string]any{"text": "X", "click_event": object} }
		show := func(id string, n int32) any {
			return hover(map[string]any{"action": "show_item", "id": id, "count": n})
		}

		rows = append(rows,
			keep(map[string]any{"sprite": "demo:icon"}),
			rewrite(map[string]any{"sprite": "icon", "atlas": "gui"}, map[string]any{"sprite": "minecraft:icon", "atlas": "minecraft:gui"}),
			rewrite(map[string]any{"object": "atlas", "sprite": "icon"}, map[string]any{"sprite": "minecraft:icon"}),
			rewrite(map[string]any{"type": "object", "sprite": "icon"}, map[string]any{"sprite": "minecraft:icon"}),
			reject(map[string]any{"object": "wrong", "sprite": "icon"}),
			reject(map[string]any{"sprite": "Bad Name"}),
			reject(map[string]any{"sprite": "icon", "atlas": "Bad Name"}),
			rewrite(map[string]any{"sprite": "icon", "atlas": "minecraft:blocks"}, map[string]any{"sprite": "minecraft:icon"}),
			rewrite(map[string]any{"sprite": "icon", "atlas": "minecraft:items"}, map[string]any{"sprite": "minecraft:icon", "atlas": "minecraft:items"}),
			rewrite(map[string]any{"player": "Reader"}, map[string]any{"player": map[string]any{"name": "Reader"}}),
			rewrite(map[string]any{"player": map[string]any{"name": "Reader"}, "hat": int8(1)}, map[string]any{"player": map[string]any{"name": "Reader"}}),
			keep(map[string]any{"player": map[string]any{"name": "Reader"}, "hat": int8(0)}),
			rewrite(map[string]any{"object": "player", "player": "Reader"}, map[string]any{"player": map[string]any{"name": "Reader"}}),
			reject(map[string]any{"player": "invalid name"}),
			keep(map[string]any{"player": map[string]any{}}),
			reject(map[string]any{"player": []int32{1, 2, 3, 4}}),
			rewrite(map[string]any{"player": "Reader", "sprite": "icon"}, map[string]any{"sprite": "minecraft:icon"}),
			reject(show("stone", 0)),
			reject(show("stone", -1)),
			rewrite(show("stone", 1), hover(map[string]any{"action": "show_item", "id": "minecraft:stone"})),
			rewrite(show("stone", 2), show("minecraft:stone", 2)),
			rewrite(show("stone", 99), show("minecraft:stone", 99)),
			reject(show("stone", 100)),
			reject(show("stone", 2147483647)),
			reject(show("air", 1)),
			rewrite(hover(map[string]any{"action": "show_item", "id": "stick", "components": map[string]any{"custom_name": map[string]any{"text": "n"}}}), hover(map[string]any{"action": "show_item", "id": "minecraft:stick", "components": map[string]any{"minecraft:custom_name": "n"}})),
			reject(hover(map[string]any{"action": "show_item", "id": "stick", "count": "2"})),
			rewrite(hover(map[string]any{"action": "show_entity", "id": "cow", "uuid": []int32{1, 2, 3, 4}, "name": map[string]any{"text": "Name"}}), hover(map[string]any{"action": "show_entity", "id": "minecraft:cow", "uuid": []int32{1, 2, 3, 4}, "name": "Name"})),
			reject(hover(map[string]any{"action": "show_entity", "id": "demo:bogus", "uuid": []int32{1, 2, 3, 4}})),
			reject(click(map[string]any{"action": "show_dialog", "dialog": "demo:other"})),
			keep(click(map[string]any{"action": "custom", "id": "demo:action", "payload": map[string]any{"k": "v"}})),
			keep(click(map[string]any{"action": "custom", "id": "demo:action", "payload": "text"})),
			reject(click(map[string]any{"action": "change_page", "page": int32(0)})),
			reject(click(map[string]any{"action": "open_url", "url": "ftp://example.org/path"})),
			reject(click(map[string]any{"action": "open_url", "url": "http://example.org/a b"})),
			reject(click(map[string]any{"action": "run_command", "command": "test\nmore"})),
			reject(map[string]any{"text": "X", "extra": nbt.List{Elem: nbt.TagString, Items: []any{}}}),
			rewrite(map[string]any{"text": "X", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"": "sub"}}}}, map[string]any{"text": "X", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"sub"}}}),
			reject(map[string]any{"selector": "bad name"}),
			reject(map[string]any{"selector": "PlayerNameThatIsTooLong"}),
			reject(map[string]any{"selector": "@unknown"}),
			keep(map[string]any{"selector": "@p[distance=..2]"}),
			rewrite(map[string]any{"nbt": "Items[0].id", "storage": "test", "separator": map[string]any{"text": ","}}, map[string]any{"nbt": "Items[0].id", "storage": "minecraft:test", "separator": ","}),
			rewrite(map[string]any{"nbt": "A", "source": "storage", "entity": "@a", "storage": "demo:tags"}, map[string]any{"nbt": "A", "storage": "demo:tags"}),
			rewrite(map[string]any{"nbt": "A", "block": "0 1 2", "storage": "demo:tags"}, map[string]any{"nbt": "A", "block": "0 1 2"}),
			reject(map[string]any{"nbt": "A", "source": "invalid", "block": "~ ~ ~"}),
			keep(map[string]any{"nbt": "A", "block": "^ ^ ^1"}),
			keep(map[string]any{"nbt": "A", "block": "~0 ~2 ~0"}),
			rewrite(map[string]any{"nbt": "A", "block": "1 2 3", "interpret": "true"}, map[string]any{"nbt": "A", "block": "1 2 3"}),
			rewrite(map[string]any{"keybind": "key.foo", "translate": "hi"}, map[string]any{"translate": "hi"}),
			rewrite(map[string]any{"keybind": "key.foo", "selector": "@p"}, map[string]any{"keybind": "key.foo"}),
			rewrite(map[string]any{"selector": "@p", "score": map[string]any{"name": "@s", "objective": "score"}}, map[string]any{"score": map[string]any{"name": "@s", "objective": "score"}}),
			reject(map[string]any{"font": "..:abc", "text": "X"}),
		)
	}

	player := func(k string, v any) any { return map[string]any{"player": map[string]any{k: v}} }
	hoverItem := func(fields map[string]any) any {
		return map[string]any{"text": "X", "hover_event": map[string]any{"action": "show_item", "id": "stick", "components": fields}}
	}
	hoverField := func(k string, v any) any { return hoverItem(map[string]any{k: v}) }
	prop := func(name, value, sig string) any {
		return player("properties", nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"name": name, "value": value, "signature": sig}}})
	}
	many := func(n int) any {
		items := make([]any, n)
		for i := range items {
			items[i] = map[string]any{"name": "x", "value": "y"}
		}
		return player("properties", nbt.List{Elem: nbt.TagCompound, Items: items})
	}
	props := func(n int, key, val string) any {
		values := make([]any, n)
		for i := range values {
			values[i] = val
		}
		return player("properties", map[string]any{key: nbt.List{Elem: nbt.TagString, Items: values}})
	}
	lineList := func(n int) nbt.List {
		items := make([]any, n)
		for i := range items {
			items[i] = "x"
		}
		return nbt.List{Elem: nbt.TagString, Items: items}
	}
	lines := func(n int) any { return hoverField("lore", lineList(n)) }
	wanted := func(fields map[string]any) any {
		return map[string]any{"text": "X", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:stick", "components": fields}}
	}
	wantHover := func(key string, value any) any { return wanted(map[string]any{"minecraft:" + key: value}) }
	removed := func(key string) any { return wanted(map[string]any{"!minecraft:" + key: map[string]any{}}) }
	copies := func(n int, key, val string) nbt.List {
		items := make([]any, n)
		for i := range items {
			items[i] = map[string]any{"name": key, "value": val}
		}
		return list(items...)
	}
	rows = append(rows,
		reject(player("id", "00000001-0000-0002-0000-000300000004")),
		keep(player("id", []int32{1, 2, 3, 4})),
		reject(player("id", "x")),
		reject(player("id", []int32{1})),
		reject(player("id", int32(7))),
		reject(player("name", int32(1))),
		keep(player("name", "")),
		keep(player("name", "A!?!")),
		reject(player("name", "0123456789abcdefg")),
		reject(player("properties", "x")),
		reject(player("properties", map[string]any{"k": "v"})),
		rewrite(player("properties", map[string]any{"k": nbt.List{Elem: nbt.TagString, Items: []any{"v", "s"}}}), player("properties", list(map[string]any{"name": "k", "value": "v"}, map[string]any{"name": "k", "value": "s"}))),
		rewrite(player("properties", nbt.List{Elem: nbt.TagEnd}), map[string]any{"player": map[string]any{}}),
		rewrite(player("properties", nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"name": "key", "value": "v", "extra": "s"}}}), player("properties", list(map[string]any{"name": "key", "value": "v"}))),
		reject(player("properties", nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"name": "k", "signature": "s"}}})),
		rewrite(player("texture", "icon"), player("texture", "minecraft:icon")),
		reject(player("texture", "Bad Name")),
		rewrite(player("cape", "cape"), player("cape", "minecraft:cape")),
		rewrite(player("elytra", "wings"), player("elytra", "minecraft:wings")),
		keep(player("model", "slim")),
		keep(player("model", "wide")),
		reject(player("model", "invalid")),
		rewrite(player("skin", "test"), map[string]any{"player": map[string]any{}}),
		rewrite(player("skin_patch", map[string]any{"texture": "test", "model": "slim"}), map[string]any{"player": map[string]any{}}),
		rewrite(map[string]any{"player": map[string]any{"id": []int32{1, 2, 3, 4}, "name": "Name", "properties": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"name": "k", "value": "v", "signature": "s"}}}, "texture": "a", "cape": "b", "elytra": "c", "model": "slim"}, "hat": int32(0)}, map[string]any{"player": map[string]any{"id": []int32{1, 2, 3, 4}, "name": "Name", "properties": list(map[string]any{"name": "k", "value": "v", "signature": "s"}), "texture": "minecraft:a", "cape": "minecraft:b", "elytra": "minecraft:c", "model": "slim"}, "hat": int8(0)}),
		reject(map[string]any{"object": int32(2), "player": "Name"}),
		reject(map[string]any{"player": "Name", "hat": "true"}),
		rewrite(hoverItem(map[string]any{}), map[string]any{"text": "X", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:stick"}}),
		reject(hoverField("x", "test")),
		rewrite(hoverField("minecraft:custom_name", "val"), wantHover("custom_name", "val")),
		rewrite(hoverField("minecraft:custom_name", map[string]any{"text": "hi"}), wantHover("custom_name", "hi")),
		rewrite(hoverField("!minecraft:custom_name", map[string]any{}), removed("custom_name")),
		reject(hoverField("!minecraft:custom_name", int8(1))),
		rewrite(hoverField("damage", int32(3)), wantHover("damage", int32(3))),
		reject(hoverField("minecraft:damage", int32(-1))),
		rewrite(hoverField("minecraft:damage", int32(3)), wantHover("damage", int32(3))),
		rewrite(hoverField("custom_data", map[string]any{"v": "yes"}), wantHover("custom_data", map[string]any{"v": "yes"})),
		rewrite(hoverField("minecraft:custom_data", map[string]any{"v": "yes"}), wantHover("custom_data", map[string]any{"v": "yes"})),
		rewrite(hoverField("minecraft:max_stack_size", int8(5)), wantHover("max_stack_size", int32(5))),
		reject(hoverField("minecraft:max_stack_size", int32(100))),
		rewrite(hoverField("minecraft:max_damage", int32(8)), wantHover("max_damage", int32(8))),
		rewrite(hoverField("minecraft:unbreakable", map[string]any{}), wantHover("unbreakable", map[string]any{})),
		keep(map[string]any{"score": map[string]any{"name": "@bad", "objective": "o"}}),
		keep(map[string]any{"score": map[string]any{"name": "bad name", "objective": "o"}}),
		rewrite(map[string]any{"translate": "A", "fallback": int32(2)}, map[string]any{"translate": "A"}),
		keep(map[string]any{"translate": "A", "with": nbt.List{Elem: nbt.TagByte, Items: []any{int8(0), int8(1), int8(-1)}}}),
		reject(map[string]any{"selector": "@p bad"}),
		keep(map[string]any{"selector": "@s[]"}),
		keep(map[string]any{"selector": "@e[limit=1]"}),
		reject(map[string]any{"nbt": "A", "block": "1.0 2 3"}),
		reject(map[string]any{"nbt": "A", "block": "0  1 2"}),
		reject(map[string]any{"nbt": "A", "block": "0 1 2 extra"}),
		reject(map[string]any{"nbt": "Name", "source": int32(7), "entity": "@s"}),
		rewrite(map[string]any{"nbt": "A", "block": "bad", "entity": "@p"}, map[string]any{"nbt": "A", "entity": "@p"}),
		rewrite(map[string]any{"text": int32(2), "translate": "A"}, map[string]any{"translate": "A"}),
		rewrite(map[string]any{"type": "translatable", "translate": "A", "text": "B"}, map[string]any{"translate": "A"}),
		reject(player("name", "λ")),
		keep(player("name", "~")),
		reject(player("name", "x\u007f")),
		keep(player("name", "x:")),
		reject(player("name", "x x")),
		reject(player("name", "a\n")),
		keep(player("name", "1234567890123456")),
		reject(player("name", "a💠")),
		keep(player("id", []int32{0, 0, 0, 0})),
		rewrite(player("id", nbt.List{Elem: nbt.TagInt, Items: []any{int32(1), int32(2), int32(3), int32(4)}}), player("id", []int32{1, 2, 3, 4})),
		rewrite(player("properties", map[string]any{}), map[string]any{"player": map[string]any{}}),
		keep(prop("", "", "")),
		keep(prop(strings.Repeat("x", 64), "y", "s")),
		reject(prop(strings.Repeat("x", 65), "y", "s")),
		keep(prop("x", strings.Repeat("v", 1024), "s")),
		keep(prop("x", strings.Repeat("v", 8193), "s")),
		reject(prop("x", "y", strings.Repeat("s", 1025))),
		keep(many(16)),
		reject(many(17)),
		reject(many(32)),
		reject(many(33)),
		reject(player("properties", nbt.List{Elem: nbt.TagString, Items: []any{"str"}})),
		reject(player("model", "default")),
		reject(player("texture", int32(1))),
		reject(map[string]any{"player": "Name", "type": int32(2)}),
		reject(map[string]any{"selector": "A!"}),
		reject(map[string]any{"selector": "λ"}),
		reject(map[string]any{"selector": ""}),
		rewrite(hoverField("!custom_name", map[string]any{"v": "y"}), removed("custom_name")),
		reject(hoverField("!unknown", map[string]any{})),
		reject(hoverField("!damage", int8(0))),
		reject(hoverField("minecraft:unbreakable", int8(1))),
		rewrite(hoverField("unbreakable", map[string]any{"show_in_tooltip": int8(1)}), wantHover("unbreakable", map[string]any{})),
		reject(hoverField("minecraft:max_damage", int32(0))),
		reject(hoverField("minecraft:max_stack_size", int32(0))),
		rewrite(hoverField("minecraft:damage", float32(2.9)), wantHover("damage", int32(2))),
		rewrite(hoverField("custom_data", "{x:7}"), wantHover("custom_data", map[string]any{"x": int32(7)})),
		reject(hoverField("custom_data", int32(2))),
		rewrite(hoverField("custom_data", map[string]any{}), wantHover("custom_data", map[string]any{})),
		rewrite(hoverField("lore", nbt.List{Elem: nbt.TagString, Items: []any{"one", "two"}}), wantHover("lore", nbt.List{Elem: nbt.TagString, Items: []any{"one", "two"}})),
		reject(hoverField("lore", "lines")),
		rewrite(hoverField("lore", nbt.List{Elem: nbt.TagEnd}), wantHover("lore", nbt.List{Elem: nbt.TagEnd, Items: []any{}})),
		reject(hoverField("custom_name", map[string]any{"unknown": "x"})),
		rewrite(hoverField("minecraft:item_name", map[string]any{"text": "yes", "unused": "x"}), wantHover("item_name", "yes")),
		reject(hoverItem(map[string]any{"damage": int32(1), "minecraft:damage": int32(2)})),
		rewrite(hoverItem(map[string]any{"damage": int32(1), "!damage": map[string]any{}}), removed("damage")),
		rewrite(hoverItem(map[string]any{"max_stack_size": int32(5), "max_damage": int32(8)}), wanted(map[string]any{"minecraft:max_stack_size": int32(5), "minecraft:max_damage": int32(8)})),
		keep(map[string]any{"nbt": "A", "block": "~.5 ~2.0 ~"}),
		reject(map[string]any{"nbt": "A", "block": "~ ~ ~ "}),
		reject(map[string]any{"nbt": "A", "block": " 1 2 3"}),
		reject(map[string]any{"nbt": "A", "block": "0 1 2.0"}),
		keep(map[string]any{"nbt": "A", "block": "^0 ^2 ^0.5"}),
		reject(map[string]any{"nbt": "A", "block": "1\t2 3"}),
		rewrite(map[string]any{"nbt": "A", "entity": "@bad", "storage": "demo:other"}, map[string]any{"nbt": "A", "storage": "demo:other"}),
		rewrite(map[string]any{"nbt": "A", "block": "bad", "storage": "test"}, map[string]any{"nbt": "A", "storage": "minecraft:test"}),
		keep(prop("k", strings.Repeat("a", 32767), strings.Repeat("b", 1024))),
		reject(prop("k", strings.Repeat("a", 32768), "s")),
		reject(prop("k", strings.Repeat("💠", 8191)+strings.Repeat("c", 16386), "s")),
		keep(many(1)),
		rewrite(props(16, "k", "v"), player("properties", copies(16, "k", "v"))),
		rewrite(player("properties", map[string]any{"k": nbt.List{Elem: nbt.TagString, Items: []any{"v", "v"}}}), player("properties", copies(2, "k", "v"))),
		rewrite(player("id", []byte{1, 2, 3, 4}), player("id", []int32{1, 2, 3, 4})),
		rewrite(player("id", []int64{1, 2, 3, 4}), player("id", []int32{1, 2, 3, 4})),
		reject(player("id", nbt.List{Elem: nbt.TagString, Items: []any{"one", "two", "three", "four"}})),
		rewrite(player("id", nbt.List{Elem: nbt.TagFloat, Items: []any{float32(1.5), float32(-2.1), float32(3.1), float32(4)}}), player("id", []int32{1, -2, 3, 4})),
		keep(map[string]any{"player": map[string]any{"id": []int32{1, 2, 3, 4}, "name": "N"}}),
		rewrite(map[string]any{"player": "x$"}, player("name", "x$")),
		keep(map[string]any{"selector": "Test.Test"}),
		keep(map[string]any{"selector": "a-b"}),
		keep(map[string]any{"selector": "+1"}),
		reject(map[string]any{"selector": "!a"}),
		rewrite(lines(256), wantHover("lore", lineList(256))),
		reject(lines(257)),
		rewrite(hoverField("lore", nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "x", "a": "b"}}}), wantHover("lore", nbt.List{Elem: nbt.TagString, Items: []any{"x"}})),
		rewrite(hoverItem(map[string]any{"damage": int32(3), "!minecraft:damage": map[string]any{}}), removed("damage")),
		rewrite(hoverItem(map[string]any{"minecraft:damage": int32(4), "!damage": map[string]any{}}), removed("damage")),
		reject(hoverField("damage", "3")),
		rewrite(hoverField("max_stack_size", int32(99)), wantHover("max_stack_size", int32(99))),
		reject(hoverField("minecraft:rarity", "legendary")),
		rewrite(hoverField("rarity", "uncommon"), wantHover("rarity", "uncommon")),
		rewrite(hoverField("item_model", "stick"), wantHover("item_model", "minecraft:stick")),
		reject(hoverField("item_model", "Bad Name")),
		reject(hoverField("minecraft:repair_cost", int32(-1))),
		rewrite(hoverField("repair_cost", int32(0)), wantHover("repair_cost", int32(0))),
		rewrite(hoverField("enchantment_glint_override", int32(-2)), wantHover("enchantment_glint_override", int8(1))),
		reject(hoverField("enchantment_glint_override", "true")),
		rewrite(hoverField("profile", "Player"), wantHover("profile", map[string]any{"name": "Player"})),
		reject(hoverField("profile", map[string]any{"id": "???"})),
		rewrite(map[string]any{"nbt": "A", "storage": "demo:store", "entity": "@p", "block": "0 1 2"}, map[string]any{"nbt": "A", "entity": "@p"}),
		rewrite(map[string]any{"nbt": "A", "storage": "demo:store", "entity": "@bad", "block": "0 1 2"}, map[string]any{"nbt": "A", "block": "0 1 2"}),
		reject(map[string]any{"nbt": "A", "source": "entity", "entity": "@bad", "storage": "demo:other"}),
		keep(map[string]any{"nbt": "A", "block": "~1 2 ~3.5"}),
	)
	return rows
}

func TestInstanceErrorComponentParity(t *testing.T) {
	runEntityReach(t, "InstMessage", func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		o := editorBlockOutput{pos: [3]int32{12, -58, 10}}
		o.placeController(m)
		accepted := 0
		for i, row := range controllerErrorCases() {
			if row.want == nil {
				continue
			}
			// A distinct size proves which request produced the record, even
			// when a pair of different inputs resolves to the same component.
			x := instancePacket{action: 2, size: [3]int32{int32(i), 1, 2}, hasMessage: 1, message: row.wire}
			sendChatWirePacket(t, m.client, server.IDPlayTestInstanceBlockActionSB, x.encode(t, o.pos))
			x.message = row.want
			o.checkController(m, fmt.Sprintf("message %d", i), x, true, nil)
			accepted++
		}
		if accepted != 179 {
			t.Fatalf("tested %d accepted components", accepted)
		}
	})
}

func TestInstanceErrorRejectionParity(t *testing.T) {
	var rows []editorFrame
	for i, x := range controllerErrorCases() {
		if x.want != nil {
			continue
		}
		body := instancePacket{action: 2, hasMessage: 1, message: x.wire}.encode(t, [3]int32{12, -58, 10})
		rows = append(rows, editorFrame{fmt.Sprintf("message-%d", i), body, -1})
	}
	if len(rows) != 131 {
		t.Fatalf("tested %d rejections", len(rows))
	}
	editorFrames(t, server.IDPlayTestInstanceBlockActionSB, "test_instance_block_action", "ServerboundTestInstanceBlockActionPacket", rows)
}

func TestInstanceProfileOmissionParity(t *testing.T) {
	runEntityReach(t, "InstProps", func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		o := editorBlockOutput{pos: [3]int32{12, -58, 10}}
		o.placeController(m)
		props := func(n int, key, val string) any {
			values := make([]any, n)
			for i := range values {
				values[i] = val
			}
			return map[string]any{"player": map[string]any{"properties": map[string]any{key: nbt.List{Elem: nbt.TagString, Items: values}}}}
		}
		for i, raw := range []any{props(17, "k", "v"), props(1, strings.Repeat("K", 65), "value"), props(1, "key", strings.Repeat("v", 32768)), map[string]any{"text": "x", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{props(17, "k", "v")}}}, "fixed"} {
			x := instancePacket{action: 2, size: [3]int32{int32(i), 1, 2}, hasMessage: 1, message: raw}
			sendChatWirePacket(t, m.client, server.IDPlayTestInstanceBlockActionSB, x.encode(t, o.pos))
			// The shorthand map decodes, but cannot be written as a list.
			// The query and update omit data. A normal edit replaces it.
			if raw != "fixed" {
				x.message = nil
			}
			o.checkController(m, fmt.Sprintf("profile %d", i), x, true, nil)
		}
	})
}
