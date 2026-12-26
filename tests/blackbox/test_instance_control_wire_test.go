//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type instancePacket struct {
	action     int32
	present    byte
	name       string
	size       [3]int32
	rotation   int32
	ignore     byte
	status     int32
	hasMessage byte
	message    any
}

func (x instancePacket) encode(t *testing.T, pos [3]int32) []byte {
	t.Helper()
	var b protocol.Buffer
	b.Position(pos[0], pos[1], pos[2])
	b.VarInt(x.action)
	b.Byte(x.present)
	if x.present != 0 {
		editorString(&b, x.name)
	}
	for _, n := range x.size {
		b.VarInt(n)
	}
	b.VarInt(x.rotation)
	b.Byte(x.ignore)
	b.VarInt(x.status)
	b.Byte(x.hasMessage)
	if x.hasMessage != 0 && x.message != nil {
		var body bytes.Buffer
		if err := nbt.WriteUnnamed(&body, x.message); err != nil {
			t.Fatal(err)
		}
		b.Raw(body.Bytes())
	}
	return b.Bytes()
}

func instanceExamples() []instancePacket {
	var rows []instancePacket
	for _, action := range []int32{0, 1, -1, 7, 128, -2147483648, 2147483647} {
		rows = append(rows, instancePacket{action: action, present: 2, name: "test:missing", size: [3]int32{2, 3, 4}, rotation: -1, ignore: 255, status: 2, hasMessage: 255, message: "hidden"})
	}
	rows = append(rows, instancePacket{action: 2}, instancePacket{action: 2})
	names := []string{"", "goal", ":entry", "demo:area", "minecraft:"}
	for i, n := range []int32{-2147483648, -7, -5, -4, -3, -2, -1, 0, 1, 2, 3, 4, 5, 7, 127, 128, 2147483647} {
		v := instancePacket{action: 2, present: byte(i + 1), name: names[i%len(names)], size: [3]int32{n, 2, -n}, rotation: n, ignore: byte(n), status: n, hasMessage: byte(n), message: "λ 💠"}
		rows = append(rows, v)
	}
	for _, text := range []any{
		"text", "", map[string]any{"text": "text"}, map[string]any{"text": "styled", "color": "red", "bold": int8(1)},
		map[string]any{"text": "known", "discard": "unused"},
		map[string]any{"translate": "commands.list.players", "fallback": "n", "with": nbt.List{Elem: nbt.TagString, Items: []any{"one", "two"}}},
		nbt.List{Elem: nbt.TagString, Items: []any{"first", "second", "third"}},
		map[string]any{"text": "message", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"added"}}},
		"the end",
	} {
		rows = append(rows, instancePacket{action: 2, present: 255, name: "test:missing", size: [3]int32{3, 2, 1}, rotation: 1, ignore: 128, status: 2, hasMessage: 2, message: text})
	}
	for _, action := range []int32{3, 4, 5, 6} {
		rows = append(rows, instancePacket{action: action, size: [3]int32{2, 1, 2}, rotation: 2, status: 2, hasMessage: 1, message: "acted"})
	}
	return rows
}

func TestInstanceControllerFramingParity(t *testing.T) {
	pos := [3]int32{-33554432, -2048, 33554431}
	empty := instancePacket{}.encode(t, pos)
	var rows []editorFrame
	for i := 0; i < len(empty); i++ {
		rows = append(rows, editorFrame{fmt.Sprintf("truncated-%d", i), empty[:i], -1})
	}
	splice := func(i int, prefix ...byte) []byte {
		b := append(bytes.Clone(empty[:i]), prefix...)
		return append(b, empty[i+1:]...)
	}
	for _, i := range []int{8, 10, 11, 12, 13, 15} {
		rows = append(rows, editorFrame{fmt.Sprintf("overlong-%d", i), splice(i, 128, 128, 128, 128, 128, 0), -1})
	}
	missingText := instancePacket{hasMessage: 1}.encode(t, pos)
	text := func(data ...byte) []byte { return append(bytes.Clone(missingText), data...) }
	rows = append(rows,
		editorFrame{"redundant-action", splice(8, 128, 128, 128, 128, 0), 0},
		editorFrame{"negative-action", instancePacket{action: -1}.encode(t, pos), 0},
		editorFrame{"no-name", splice(9, 1)[:10], -1},
		editorFrame{"short-name", splice(9, 1, 5, 'x')[:13], -1},
		editorFrame{"bad-name", instancePacket{present: 1, name: "White space"}.encode(t, pos), -1},
		editorFrame{"empty-name", instancePacket{present: 255}.encode(t, pos), 0},
		editorFrame{"limit-name", instancePacket{present: 128, name: strings.Repeat("a", 32767)}.encode(t, pos), 0},
		editorFrame{"long-name", instancePacket{present: 128, name: strings.Repeat("a", 32768)}.encode(t, pos), -1},
		editorFrame{"limits", instancePacket{action: 2147483647, present: 2, name: "test:cell", size: [3]int32{-2147483648, -1, 2147483647}, rotation: -2147483648, ignore: 128, status: 2147483647, hasMessage: 255, message: "x"}.encode(t, pos), 0},
		editorFrame{"no-error-text", text(), -1},
		editorFrame{"end", text(0), -1},
		editorFrame{"integer", text(3, 0, 0, 0, 1), -1},
		editorFrame{"short-string", text(8, 0, 3, 'a', 'b'), -1},
		editorFrame{"unknown-tag", text(127), -1},
		editorFrame{"empty-map", text(10, 0), -1},
		editorFrame{"empty-list", text(9, 0, 0, 0, 0, 0), -1},
		editorFrame{"full-message", instancePacket{hasMessage: 2, message: strings.Repeat("漢", 21845)}.encode(t, pos), 0},
		editorFrame{"trailing", append(empty, 1, 2, 3), 3},
	)
	editorFrames(t, server.IDPlayTestInstanceBlockActionSB, "test_instance_block_action", "ServerboundTestInstanceBlockActionPacket", rows)
}

var controllerTagOrder = []string{"error_message", "test", "size", "ignore_entities", "rotation", "status", "color", "shadow_color", "text", "bold", "strikethrough", "italic", "obfuscated"}

func (x instancePacket) record() map[string]any {
	rot := [...]string{"none", "clockwise_90", "180", "counterclockwise_90"}[uint32(x.rotation)&3]
	state := "cleared"
	if x.status == 1 {
		state = "running"
	}
	if x.status == 2 {
		state = "finished"
	}
	if x.action == 3 {
		state = "cleared"
	}
	ignore := int8(0)
	if x.ignore != 0 {
		ignore = 1
	}
	data := map[string]any{"size": x.size[:], "rotation": rot, "status": state, "ignore_entities": ignore}
	if x.present != 0 {
		name := x.name
		if strings.HasPrefix(name, ":") {
			name = "minecraft" + name
		} else if !strings.Contains(name, ":") {
			name = "minecraft:" + name
		}
		data["test"] = name
	}
	if x.action != 3 && x.hasMessage != 0 {
		data["error_message"] = x.message
	}
	return data
}

func (o *editorBlockOutput) checkController(m *entityReachProbe, label string, x instancePacket, changed bool, observe func(conformance.Packet)) {
	t := m.t
	t.Helper()
	var query []byte
	watch := o.observer(t)
	tag := editorBlockTag(m, o.pos, func(p conformance.Packet) {
		watch(p)
		if observe != nil {
			observe(p)
		}
		if p.ID == server.IDPlayTagQueryCB {
			query = bytes.Clone(p.Data)
		}
	})
	tx := m.tx
	waitInventoryFrames(m, func(p conformance.Packet) {
		watch(p)
		if observe != nil {
			observe(p)
		}
	})
	fields := map[string]any{"components": map[string]any{}}
	if x.hasMessage == 0 || x.message != nil {
		fields["data"] = x.record()
	}
	if !reflect.DeepEqual(tag, fields) {
		t.Fatalf("%s record %#v, want %#v", label, tag, fields)
	}
	var value bytes.Buffer
	if err := nbt.WriteUnnamedSeq(&value, fields, controllerTagOrder); err != nil {
		t.Fatal(err)
	}
	var body protocol.Buffer
	body.VarInt(tx)
	body.Raw(value.Bytes())
	if !bytes.Equal(body.Bytes(), query) {
		t.Fatalf("%s query %d got %x, want %x", label, tx, query, body.Bytes())
	}
	delete(fields, "components")
	o.checkPair(t, label, 21742, 46, fields, controllerTagOrder, changed)
}

func (o *editorBlockOutput) placeController(m *entityReachProbe) {
	t := m.t
	t.Helper()
	if err := m.client.Command(fmt.Sprintf("setblock %d %d %d test_instance_block", o.pos[0], o.pos[1], o.pos[2])); err != nil {
		t.Fatal(err)
	}
	if err := compactSaveFence(m.ctx, m.client, "controller-ready", o.observer(t)); err != nil {
		t.Fatal(err)
	}
	o.checkController(m, "initial", instancePacket{}, true, nil)
}

type controllerReplies []conformance.Packet

func (out *controllerReplies) observe(p conformance.Packet) {
	if p.ID == server.LatestVersion().IDs.PlayTestInstanceStatus || p.ID == server.IDPlaySystemChatCB && bytes.Contains(p.Data, []byte("test_instance_block.")) {
		*out = append(*out, p)
	}
}

func (out controllerReplies) check(t *testing.T, label string, query bool, key string, pos [3]int32) {
	t.Helper()
	if !query && key == "" {
		if len(out) != 0 {
			t.Fatalf("%s unexpected replies %d", label, len(out))
		}
		return
	}
	if len(out) != 1 {
		t.Fatalf("%s replies %d, want one", label, len(out))
	}
	id := int32(server.IDPlaySystemChatCB)
	tag := map[string]any{"color": "red"}
	if query {
		tag["translate"] = "test_instance.description.no_test"
		id = server.LatestVersion().IDs.PlayTestInstanceStatus
	} else {
		tag["translate"] = "test_instance_block.error." + key
		tag["with"] = nbt.List{Elem: nbt.TagInt, Items: []any{pos[0], pos[1], pos[2]}}
	}
	var want bytes.Buffer
	if err := nbt.WriteUnnamed(&want, tag); err != nil {
		t.Fatal(err)
	}
	want.WriteByte(0) // absent size for a query, overlay disabled for chat
	if p := out[0]; p.ID != id || !bytes.Equal(p.Data, want.Bytes()) {
		t.Fatalf("%s reply %#x %x, want %#x %x", label, p.ID, p.Data, id, want.Bytes())
	}
}

func TestInstanceControllerPacketParity(t *testing.T) {
	runEntityReach(t, "InstControl", func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		o := editorBlockOutput{pos: [3]int32{14, -57, 12}}
		o.placeController(m)
		var current instancePacket
		for i, x := range instanceExamples() {
			label := fmt.Sprintf("row %d action %d", i, x.action)
			sendChatWirePacket(t, m.client, server.IDPlayTestInstanceBlockActionSB, x.encode(t, o.pos))
			changed := x.action >= 2 && x.action <= 6
			if changed {
				current = x
			}
			// Both shorthand inputs have a canonical form on the wire.
			switch raw := x.message.(type) {
			case map[string]any:
				if raw["text"] == "text" || raw["text"] == "known" {
					current.message = raw["text"]
				}
			case nbt.List:
				current.message = map[string]any{"text": "first", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"second", "third"}}}
			}
			var replies controllerReplies
			o.checkController(m, label, current, changed, replies.observe)
			key := ""
			switch x.action {
			case 4, 5:
				key = "unable_to_save"
			case 6:
				key = "no_test"
			}
			replies.check(t, label, !changed, key, o.pos)
		}
	})
}

func TestInstanceControllerPermissionParity(t *testing.T) {
	runEditorPermissions(t, func(m *entityReachProbe, actors []editorActor) {
		t := m.t
		o := editorBlockOutput{pos: [3]int32{12, -56, 10}}
		o.placeController(m)
		var current instancePacket
		serial := int32(0)
		apply := func(a editorActor, target [3]int32, action int32, mode string, allowed bool) {
			t.Helper()
			serial++
			label := fmt.Sprintf("%s %s action %d at %v", a.name, mode, action, target)
			x := instancePacket{action: action, present: 2, name: "test:missing", size: [3]int32{2, 3, 4}, rotation: serial, ignore: 2, status: 2, hasMessage: 1, message: label}
			var replies controllerReplies
			sendChatWirePacket(t, a.client, server.IDPlayTestInstanceBlockActionSB, x.encode(t, target))
			watch := o.observer(t)
			editorReceipt(t, a.client, func(p conformance.Packet) {
				replies.observe(p)
				if a.client == m.client {
					watch(p)
				}
			})
			changed := allowed && action == 2
			if changed {
				current = x
			}
			o.checkController(m, label, current, changed, nil)
			replies.check(t, label, allowed && action == 1, "", o.pos)
		}
		for _, a := range actors {
			for _, action := range []int32{1, 2} {
				apply(a, o.pos, action, "creative", a.level >= 2)
			}
		}
		for _, mode := range []string{"survival", "adventure", "spectator", "creative"} {
			movingBorderReply(t, m.command("gamemode "+mode), "commands.gamemode.success.self")
			noteUseCondition(t, m.movingBorderDriver, "if entity @s[gamemode="+mode+"]")
			for _, action := range []int32{1, 2} {
				apply(actors[0], o.pos, action, mode, mode == "creative")
			}
		}
		for _, pos := range [][3]int32{{10, -57, 10}, {10, -61, 10}, {33554431, 2047, -33554432}} {
			for _, action := range []int32{1, 2} {
				apply(actors[0], pos, action, "wrong", false)
			}
		}
	})
}
