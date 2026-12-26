//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type jigRequest struct {
	name, target, pool, final, joint string
	selection, placement             int32
}

func (x jigRequest) packet(pos [3]int32) []byte {
	var b protocol.Buffer
	b.Position(pos[0], pos[1], pos[2])
	for _, s := range []string{x.name, x.target, x.pool, x.final, x.joint} {
		editorString(&b, s)
	}
	b.VarInt(x.selection)
	b.VarInt(x.placement)
	return b.Bytes()
}

func jigExamples() []jigRequest {
	return []jigRequest{
		{"", "", "", "", "", 0, 0},
		{".:door", "...:anchor", "example:cell", "minecraft:air", "aligned", 23, 31},
		{":", "goal", ":empty", "minecraft:air", "aligned", -1, 2147483647},
		{"minecraft:entry", "link", "dataset:hall/doors", "minecraft:stone", "rollable", -2147483648, -19},
		{"plain", "target", "empty", " 💠 λ\n\t", "rollAble", 41, 16},
		{"test:door", "a1.2_-:wall/turn", "key:", "state/???\x00", "rollable", 880, 2},
		{"test:door", "a1.2_-:wall/turn", "key:", "state/???\x00", "rollable", 880, 2},
		{"door", "goal", "empty", "\xff\xed\xa0\x80", "\xff", 120, 306},
		{"structure:door", "hallway", "pool", strings.Repeat("a", 32765) + "💠", strings.Repeat("漢", 32767), 2147483647, -2147483648},
		{strings.Repeat("x", 32767), strings.Repeat("y", 32767), strings.Repeat("z", 32767), strings.Repeat("漢", 21845), "aligned", 230, -4},
	}
}

func TestJigsawFramingParity(t *testing.T) {
	pos := [3]int32{-33554432, -2048, 33554431}
	ok := jigRequest{}.packet(pos)
	rows := []editorFrame{{"empty", nil, -1}, {"short-position", ok[:7], -1}}
	names := [...]string{"name", "target", "pool", "final", "joint"}
	for i, field := range names {
		body := func(s string) []byte {
			var x jigRequest
			*[5]*string{&x.name, &x.target, &x.pool, &x.final, &x.joint}[i] = s
			return x.packet(pos)
		}
		rows = append(rows, editorFrame{"no-" + field, ok[:8+i], -1},
			editorFrame{"short-" + field, append(bytes.Clone(ok[:8+i]), 2, 'a'), -1},
			editorFrame{"long-" + field, body(strings.Repeat("x", 32768)), -1})
		if i < 3 {
			for j, value := range []string{"Mine:cap", "test:space space", "abc:two:parts", "🧭", "\xff"} {
				rows = append(rows, editorFrame{fmt.Sprintf("bad-%s-%d", field, j), body(value), -1})
			}
		}
	}
	priorities := func(p ...byte) []byte { return append(bytes.Clone(ok[:13]), p...) }
	rows = append(rows,
		editorFrame{"no-selection", ok[:13], -1},
		editorFrame{"no-placement", ok[:14], -1},
		editorFrame{"short-placement", priorities(0, 128), -1},
		editorFrame{"long-selection", priorities(128, 128, 128, 128, 128, 0, 0), -1},
		editorFrame{"long-placement", priorities(0, 128, 128, 128, 128, 128, 0), -1},
		editorFrame{"redundant", priorities(128, 128, 128, 128, 0, 254, 255, 255, 255, 15), 0},
		editorFrame{"empty-fields", ok, 0},
		editorFrame{"units", jigRequest{final: strings.Repeat("漢", 32767), joint: strings.Repeat("漢", 32767)}.packet(pos), 0},
		editorFrame{"byte-limit", jigRequest{joint: strings.Repeat("漢", 32767) + "a"}.packet(pos), -1},
		editorFrame{"trailing", append(ok, 0, 1, 2), 3})
	editorFrames(t, server.IDPlaySetJigsawBlockSB, "set_jigsaw_block", "ServerboundSetJigsawBlockPacket", rows)
}

func jigGenerateBody(pos [3]int32, depth int32, keep byte) []byte {
	var b protocol.Buffer
	b.Position(pos[0], pos[1], pos[2])
	b.VarInt(depth)
	b.Byte(keep)
	return b.Bytes()
}

func TestJigsawGenerateFramingParity(t *testing.T) {
	pos := [3]int32{33554431, 2047, -33554432}
	ok := jigGenerateBody(pos, 0, 0)
	field := func(v ...byte) []byte { return append(bytes.Clone(ok[:8]), v...) }
	editorFrames(t, server.IDPlayJigsawGenerateSB, "jigsaw_generate", "ServerboundJigsawGeneratePacket", []editorFrame{
		{"empty", nil, -1},
		{"short-position", ok[:7], -1},
		{"no-depth", ok[:8], -1},
		{"short-depth", field(128), -1},
		{"long-depth", field(128, 128, 128, 128, 128, 0, 1), -1},
		{"redundant", field(128, 128, 128, 128, 0, 128), 0},
		{"minimum", jigGenerateBody(pos, -2147483648, 127), 0},
		{"maximum", jigGenerateBody(pos, 2147483647, 255), 0},
		{"missing-keep", ok[:9], -1},
		{"trailing", append(ok, 1, 2, 3, 4), 4},
	})
}
func (x jigRequest) fields() map[string]any {
	id := func(value string) string {
		if !strings.Contains(value, ":") {
			return "minecraft:" + value
		}
		if strings.HasPrefix(value, ":") {
			return "minecraft" + value
		}
		return value
	}
	joint := "aligned"
	if x.joint == "rollable" {
		joint = x.joint
	}
	return map[string]any{
		"name": id(x.name), "target": id(x.target), "pool": id(x.pool),
		"final_state": x.final, "joint": joint, "selection_priority": x.selection, "placement_priority": x.placement,
	}
}

// Verify the raw compound, including the four entries that share a
// bucket, independently of the sorted map comparison.
func (o *editorBlockOutput) checkJigsaw(m *entityReachProbe, label string, x jigRequest, changed bool) {
	t := m.t
	t.Helper()
	watch := o.observer(t)
	var raw []byte
	tag := editorBlockTag(m, o.pos, func(p conformance.Packet) {
		watch(p)
		if p.ID == server.IDPlayTagQueryCB {
			raw = bytes.Clone(p.Data)
		}
	})
	tx := m.tx
	waitInventoryFrames(m, watch)
	fields := x.fields()
	fields["components"] = map[string]any{}
	if !reflect.DeepEqual(tag, fields) {
		t.Fatalf("%s mismatched fields for %d final state bytes and %d identifier bytes", label, len(x.final), len(x.name))
	}
	var body bytes.Buffer
	order := []string{"components", "joint", "name", "pool", "final_state", "placement_priority", "selection_priority", "target"}
	if err := nbt.WriteUnnamedSeq(&body, fields, order); err != nil {
		t.Fatal(err)
	}
	var want protocol.Buffer
	want.VarInt(tx)
	want.Raw(body.Bytes())
	if !bytes.Equal(raw, want.Bytes()) {
		t.Fatalf("%s query %d got %d bytes, want %d in field order", label, tx, len(raw), want.Len())
	}
	delete(fields, "components")
	o.checkPair(t, label, 21731, 31, fields, order, changed)
}

func (o *editorBlockOutput) placeJigsaw(m *entityReachProbe) jigRequest {
	t := m.t
	t.Helper()
	command := fmt.Sprintf("setblock %d %d %d jigsaw[orientation=up_north]", o.pos[0], o.pos[1], o.pos[2])
	if err := m.client.Command(command); err != nil {
		t.Fatal(err)
	}
	if err := compactSaveFence(m.ctx, m.client, "jigsaw-installed", o.observer(t)); err != nil {
		t.Fatal(err)
	}
	seed := jigRequest{"empty", "empty", "empty", "minecraft:air", "rollable", 0, 0}
	o.checkJigsaw(m, "seed", seed, true)
	return seed
}

func TestJigsawPacketParity(t *testing.T) {
	runEntityReach(t, "JigInput", func(m *entityReachProbe) {
		enableInventoryClock(m)
		o := editorBlockOutput{pos: [3]int32{13, -60, 13}}
		o.placeJigsaw(m)
		for i, x := range jigExamples() {
			sendChatWirePacket(m.t, m.client, server.IDPlaySetJigsawBlockSB, x.packet(o.pos))
			if x.final == "\xff\xed\xa0\x80" {
				x.final = "��"
			}
			o.checkJigsaw(m, fmt.Sprintf("edit %d", i), x, true)
		}
	})
}

func TestJigsawPermissionParity(t *testing.T) {
	runEditorPermissions(t, func(m *entityReachProbe, actors []editorActor) {
		t := m.t
		o := editorBlockOutput{pos: [3]int32{12, -60, 11}}
		current := o.placeJigsaw(m)
		serial := int32(0)
		edit := func(actor editorActor, target [3]int32, mode string, allowed bool) {
			t.Helper()
			serial++
			value := jigRequest{"demo:door", "goal", "empty", actor.name + mode, "rollable", serial, -serial}
			sendChatWirePacket(t, actor.client, server.IDPlaySetJigsawBlockSB, value.packet(target))
			var watch func(conformance.Packet)
			if actor.client == m.client {
				watch = o.observer(t)
			}
			editorReceipt(t, actor.client, watch)
			if allowed {
				current = value
			}
			o.checkJigsaw(m, fmt.Sprintf("%s %s %v", actor.name, mode, target), current, allowed)
		}
		for _, actor := range actors {
			edit(actor, o.pos, "creative", actor.level >= 2)
		}
		for _, mode := range []string{"survival", "adventure", "spectator", "creative"} {
			movingBorderReply(t, m.command("gamemode "+mode), "commands.gamemode.success.self")
			noteUseCondition(t, m.movingBorderDriver, "if entity @s[gamemode="+mode+"]")
			edit(actors[0], o.pos, mode, mode == "creative")
		}
		for _, pos := range [][3]int32{{10, -60, 10}, {10, -61, 10}, {33554431, 2047, -33554432}} {
			edit(actors[0], pos, "wrong", false)
		}
	})
}

func TestJigsawFinalStateLimitParity(t *testing.T) {
	// The final state is an unchecked string in this editor, even if
	// the text would never parse as a block. A viewer sees the state
	// change before its oversized NBT payload terminates the connection.
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor("JigLimit")}, nil)
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, host.addr, 776, "JigLimit")
			placeNoteUsePlayer(t, ctx, c, [3]float64{0.5, -60, 0.5})
			m := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
			movingBorderReply(t, m.command("tick freeze"), "commands.tick.status.frozen")
			enableInventoryClock(m)
			o := editorBlockOutput{pos: [3]int32{12, -60, 11}}
			x := o.placeJigsaw(m)
			x.final = strings.Repeat("漢", 21845)
			sendChatWirePacket(t, c, server.IDPlaySetJigsawBlockSB, x.packet(o.pos))
			o.checkJigsaw(m, "65535", x, true)
			x.final += "a"
			sendChatWirePacket(t, c, server.IDPlaySetJigsawBlockSB, x.packet(o.pos))
			o.checkEncodingDisconnect(m, 21731)
		})
	}
}
