//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type structureRequest struct {
	action, mode     int32
	name             string
	offset, size     [3]byte
	mirror, rotation int32
	metadata         string
	integrity        float32
	seed             int64
	flags            byte
}

func (x structureRequest) packet(pos [3]int32) []byte {
	var b protocol.Buffer
	b.Position(pos[0], pos[1], pos[2])
	b.VarInt(x.action)
	b.VarInt(x.mode)
	editorString(&b, x.name)
	b.Raw(x.offset[:])
	b.Raw(x.size[:])
	b.VarInt(x.mirror)
	b.VarInt(x.rotation)
	editorString(&b, x.metadata)
	b.Float(x.integrity)
	b.VarLong(x.seed)
	b.Byte(x.flags)
	return b.Bytes()
}

func structureExamples() []structureRequest {
	var rows []structureRequest
	pattern := []byte{128, 129, 207, 208, 209, 255, 0, 1, 2, 47, 48, 49, 63, 96, 126, 127}
	fraction := []float32{0, -1, 1, 1.5, math.Float32frombits(0x80000000), 0.75, math.SmallestNonzeroFloat32, math.MaxFloat32, float32(math.Inf(-1)), float32(math.Inf(1)), math.Float32frombits(0x7fc00000), math.Float32frombits(0xffc12345), 0.001, 0.49999997, 0.50000006, 1}
	for i, v := range pattern {
		x := structureRequest{
			mode: int32(i % 4), name: "demo:room",
			offset: [3]byte{v, pattern[(i+3)%16], pattern[(i+6)%16]},
			size:   [3]byte{pattern[(i+9)%16], pattern[(i+12)%16], pattern[(i+15)%16]},
			mirror: int32(i % 3), rotation: int32((i / 4) % 4), metadata: fmt.Sprintf("data-%d", i), integrity: fraction[i],
			seed: []int64{0, 1, 127, 128, -1, 16384, math.MinInt64, math.MaxInt64}[i%8], flags: byte(i),
		}
		rows = append(rows, x)
	}
	rows = append(rows, rows[len(rows)-1])
	for _, name := range []string{"", "entry", ":foo", ":", "demo:", "spaces here", "A", "d:e:f", "test/entry", "..:ignored", "\xff\xed\xa0\x80", "λ", "ok", strings.Repeat("a", 32767)} {
		rows = append(rows, structureRequest{mode: 3, name: name, integrity: 1, flags: 255, metadata: "data\x00\n💠"})
	}
	for _, data := range []string{strings.Repeat("漢", 128), strings.Repeat("💠", 64), "\xff\xed\xa0\x80"} {
		rows = append(rows, structureRequest{mode: 2, name: "replacement", metadata: data, flags: 0xf0, integrity: 0.25})
	}
	return rows
}

func TestStructurePacketFramingParity(t *testing.T) {
	pos := [3]int32{-33554432, -2048, 33554431}
	bare := structureRequest{}.packet(pos)
	var rows []editorFrame
	for i := 0; i < len(bare); i++ {
		rows = append(rows, editorFrame{fmt.Sprintf("truncated-%d", i), bare[:i], -1})
	}
	replace := func(i int, prefix ...byte) []byte {
		v := append(bytes.Clone(bare[:i]), prefix...)
		return append(v, bare[i+1:]...)
	}
	for _, i := range []int{8, 9, 10, 17, 18, 19, 24} {
		limit := 5
		if i == 24 {
			limit = 10
		}
		redundant := bytes.Repeat([]byte{128}, limit-1)
		rows = append(rows,
			editorFrame{fmt.Sprintf("overlong-%d", i), replace(i, append(redundant, 128, 0)...), -1},
			editorFrame{fmt.Sprintf("redundant-%d", i), replace(i, append(redundant, 0)...), 0},
		)
	}
	for _, i := range []int{8, 9, 17, 18} {
		upper := byte(4)
		if i == 17 {
			upper = 3
		}
		rows = append(rows, editorFrame{fmt.Sprintf("negative-%d", i), replace(i, 255, 255, 255, 255, 15), -1}, editorFrame{fmt.Sprintf("too-high-%d", i), replace(i, upper), -1})
	}
	rows = append(rows,
		editorFrame{"name-byte-limit", structureRequest{name: strings.Repeat("漢", 32767)}.packet(pos), 0},
		editorFrame{"name-too-many-bytes", structureRequest{name: strings.Repeat("漢", 32768)}.packet(pos), -1},
		editorFrame{"name-too-many-units", structureRequest{name: strings.Repeat("a", 32768)}.packet(pos), -1},
		editorFrame{"name-negative", replace(10, 255, 255, 255, 255, 15), -1},
		editorFrame{"name-short", replace(10, 32), -1},
		editorFrame{"metadata-negative", replace(19, 255, 255, 255, 255, 15), -1},
		editorFrame{"metadata-short", replace(19, 7), -1},
		editorFrame{"metadata-byte-limit", structureRequest{metadata: strings.Repeat("漢", 128)}.packet(pos), 0},
		editorFrame{"metadata-too-many-bytes", structureRequest{metadata: strings.Repeat("漢", 129)}.packet(pos), -1},
		editorFrame{"metadata-too-many-units", structureRequest{metadata: strings.Repeat("a", 129)}.packet(pos), -1},
		editorFrame{"supplementary", structureRequest{metadata: strings.Repeat("💠", 64), name: strings.Repeat("💠", 16383) + "a"}.packet(pos), 0},
		editorFrame{"supplementary-overflow", structureRequest{metadata: strings.Repeat("💠", 65)}.packet(pos), -1},
		editorFrame{"high-bits", structureRequest{flags: 0xff, seed: math.MinInt64, integrity: float32(math.Inf(-1))}.packet(pos), 0},
		editorFrame{"trailing", append(bytes.Clone(bare), 4, 5), 2},
	)
	editorFrames(t, server.IDPlaySetStructureBlockSB, "set_structure_block", "ServerboundSetStructureBlockPacket", rows)
}

var structurePacketOrder = strings.Fields("metadata mirror components ignoreEntities powered seed author rotation posX mode posY sizeX posZ integrity showair name strict sizeY sizeZ showboundingbox")

// The names exercised here include an implicit namespace, an empty
// path, invalid syntax and the replacement characters Java decodes.
func structurePacketName(name string) string {
	switch name {
	case "", "spaces here", "A", "d:e:f", "..:ignored", "\xff\xed\xa0\x80", "λ", "Bad Name":
		return ""
	}
	if strings.HasPrefix(name, ":") {
		return "minecraft" + name
	}
	if !strings.Contains(name, ":") {
		return "minecraft:" + name
	}
	return name
}

func structureDecoded(s string) string {
	if s == "\xff\xed\xa0\x80" {
		return "��"
	}
	return s
}

func (x structureRequest) fields() map[string]any {
	p := map[string]any{
		"name": structurePacketName(x.name), "author": "Keeper", "metadata": structureDecoded(x.metadata),
		"mirror":   [...]string{"NONE", "LEFT_RIGHT", "FRONT_BACK"}[x.mirror],
		"mode":     [...]string{"SAVE", "LOAD", "CORNER", "DATA"}[x.mode],
		"rotation": [...]string{"NONE", "CLOCKWISE_90", "CLOCKWISE_180", "COUNTERCLOCKWISE_90"}[x.rotation],
		"powered":  int8(0), "seed": x.seed,
	}
	for i, suffix := range []string{"X", "Y", "Z"} {
		p["pos"+suffix] = min(int32(48), max(int32(-48), int32(int8(x.offset[i]))))
		p["size"+suffix] = min(int32(48), max(int32(0), int32(int8(x.size[i]))))
	}
	for bit, key := range []string{"ignoreEntities", "showair", "showboundingbox", "strict"} {
		p[key] = int8(x.flags >> bit & 1)
	}
	v := x.integrity
	if v <= 0 {
		v = 0
	} else if v > 1 {
		v = 1
	}
	p["integrity"] = v
	return p
}

type structureOutput struct {
	editorBlockOutput
	messages [][]byte
}

func (o *structureOutput) watch(p conformance.Packet) {
	if p.ID == server.IDPlaySystemChatCB && bytes.Contains(p.Data, []byte("structure_block.")) {
		o.messages = append(o.messages, bytes.Clone(p.Data))
	}
}

func (o *structureOutput) checkFeedback(t *testing.T, label, key, name string) {
	t.Helper()
	messages := o.messages
	o.messages = nil
	if key == "" {
		if len(messages) != 0 {
			t.Fatalf("%s unexpected feedback %x", label, messages)
		}
		return
	}
	fields := map[string]any{"translate": "structure_block." + key}
	if key != "size_failure" {
		fields["with"] = nbt.List{Elem: nbt.TagString, Items: []any{name}}
	}
	var want bytes.Buffer
	if err := nbt.WriteUnnamed(&want, fields); err != nil {
		t.Fatal(err)
	}
	want.WriteByte(0)
	if len(messages) != 1 || !bytes.Equal(messages[0], want.Bytes()) {
		t.Fatalf("%s feedback got %x, want %x", label, messages, want.Bytes())
	}
}

func (o *structureOutput) check(m *entityReachProbe, label string, x structureRequest, key string, changed, placed bool) {
	t := m.t
	t.Helper()
	var query []byte
	watch := o.observer(t)
	tag := editorBlockTag(m, o.pos, func(p conformance.Packet) {
		watch(p)
		o.watch(p)
		if p.ID == server.IDPlayTagQueryCB {
			query = bytes.Clone(p.Data)
		}
	})
	tx := m.tx
	waitInventoryFrames(m, func(p conformance.Packet) { watch(p); o.watch(p) })
	fields := x.fields()
	name := fields["name"].(string)
	if key == "invalid_structure_name" {
		name = structureDecoded(x.name)
	}
	o.checkFeedback(t, label, key, name)
	fields["components"] = map[string]any{}
	var payload bytes.Buffer
	if err := nbt.WriteUnnamedSeq(&payload, fields, structurePacketOrder); err != nil {
		t.Fatal(err)
	}
	var want protocol.Buffer
	want.VarInt(tx)
	want.Raw(payload.Bytes())
	// Compare bytes so distinct NaN payloads and signed zeros are visible.
	if !bytes.Equal(want.Bytes(), query) {
		t.Fatalf("%s query %d got %d bytes, want %d, fields %v", label, tx, len(query), len(want.Bytes()), tag)
	}
	delete(fields, "components")
	state := [...]int32{21722, 21723, 21724, 21725}[x.mode]
	if placed {
		// The template and controller share one section. The controller
		// is the first changed block, then the single gold block.
		if len(o.packets) != 2 || o.packets[0].ID != server.LatestVersion().IDs.PlaySectionBlocksUpdate || o.packets[1].ID != server.IDPlayBlockEntityData {
			t.Fatalf("%s expected a section and a block entity, got %d packets", label, len(o.packets))
		}
		var section protocol.Buffer
		section.Long(0xffffc) // Section (0,-4,0).
		section.VarInt(2)
		section.VarLong(int64(state)<<12 | 9<<8 | 11<<4 | 9)
		section.VarLong(2338<<12 | 10<<8 | 11<<4 | 9)
		if !bytes.Equal(o.packets[0].Data, section.Bytes()) {
			t.Fatalf("%s placed section %x, want %x", label, o.packets[0].Data, section.Bytes())
		}
		o.checkData(t, label, o.packets[1], 21, fields, structurePacketOrder)
		o.packets = nil
		return
	}
	o.checkPair(t, label, state, 21, fields, structurePacketOrder, changed)
}

func (o *structureOutput) place(m *entityReachProbe) structureRequest {
	t := m.t
	t.Helper()
	o.pos = [3]int32{9, -55, 11}
	if err := m.client.Command(`setblock 9 -55 11 structure_block[mode=data]{author:"Keeper",mode:"DATA"}`); err != nil {
		t.Fatal(err)
	}
	if err := compactSaveFence(m.ctx, m.client, "structure-ready", o.observer(t)); err != nil {
		t.Fatal(err)
	}
	initial := structureRequest{mode: 3, offset: [3]byte{0, 1, 0}, integrity: 1, flags: 5}
	o.check(m, "initial", initial, "", true, false)
	return initial
}

func TestStructurePacketFieldsParity(t *testing.T) {
	runEntityReach(t, "StructInput", func(m *entityReachProbe) {
		enableInventoryClock(m)
		var out structureOutput
		out.place(m)
		for i, x := range structureExamples() {
			sendChatWirePacket(m.t, m.client, server.IDPlaySetStructureBlockSB, x.packet(out.pos))
			key := ""
			if structurePacketName(x.name) == "" {
				key = "invalid_structure_name"
			}
			out.check(m, fmt.Sprintf("row %d", i), x, key, true, false)
		}
	})
}

func TestStructurePacketPermissionParity(t *testing.T) {
	runEditorPermissions(t, func(m *entityReachProbe, actors []editorActor) {
		t := m.t
		var out structureOutput
		current := out.place(m)
		serial := 0
		apply := func(a editorActor, pos [3]int32, mode string, allowed bool) {
			t.Helper()
			serial++
			label := fmt.Sprintf("%s %s at %v", a.name, mode, pos)
			x := structureRequest{mode: int32(serial % 4), name: "demo:direct", metadata: label, seed: int64(serial), flags: byte(serial)}
			watch := out.observer(t)
			sendChatWirePacket(t, a.client, server.IDPlaySetStructureBlockSB, x.packet(pos))
			editorReceipt(t, a.client, func(p conformance.Packet) {
				out.watch(p)
				if a.client == m.client {
					watch(p)
				}
			})
			if allowed {
				current = x
			}
			out.check(m, label, current, "", allowed, false)
		}
		for _, a := range actors {
			apply(a, out.pos, "creative", a.level >= 2)
		}
		for _, mode := range []string{"survival", "adventure", "spectator", "creative"} {
			movingBorderReply(t, m.command("gamemode "+mode), "commands.gamemode.success.self")
			noteUseCondition(t, m.movingBorderDriver, "if entity @s[gamemode="+mode+"]")
			apply(actors[0], out.pos, mode, mode == "creative")
		}
		for _, pos := range [][3]int32{{10, -57, 10}, {10, -61, 10}, {33554431, 2047, -33554432}} {
			apply(actors[0], pos, "wrong", false)
		}
	})
}

// The action and mode are independent ordinals. Keep the template on
// disk for this run so later requests see the first successful save.
func TestStructurePacketActionsParity(t *testing.T) {
	runEditorWorld(t, nil, t.TempDir(), func(m *entityReachProbe, _ []editorActor) {
		t := m.t
		var out structureOutput
		out.place(m)
		set := func(block string) {
			t.Helper()
			m.command("setblock " + block)
			// A cell changed by the fixture in the same tick as the edit
			// would be batched into the section update under test.
			waitInventoryFrames(m, func(conformance.Packet) {})
		}
		set("10 -55 11 gold_block")
		noteUseCondition(t, m.movingBorderDriver, "if block 10 -55 11 gold_block")
		base := structureRequest{name: "demo:entry", offset: [3]byte{1, 0, 0}, size: [3]byte{1, 1, 1}, metadata: "fixed", integrity: 1, seed: 42, flags: 5}
		send := func(label string, x, want structureRequest, reply string, placed bool) {
			t.Helper()
			sendChatWirePacket(t, m.client, server.IDPlaySetStructureBlockSB, x.packet(out.pos))
			out.check(m, label, want, reply, true, placed)
		}
		for action := int32(0); action < 4; action++ {
			for mode := int32(0); mode < 4; mode++ {
				x := base
				x.action = action
				x.mode = mode
				if action == 2 {
					if mode == 0 {
						set("10 -55 11 air")
					}
					if mode == 1 || mode == 2 {
						x.size = [3]byte{2, 1, 2}
					}
				}
				want := x
				key := ""
				switch action {
				case 1:
					key = "save_failure"
					if mode == 0 {
						key = "save_success"
					}
				case 2:
					key = "load_not_found"
					if mode == 1 {
						key = "load_prepare"
						want.size = base.size
					}
				case 3:
					key = "size_failure"
				}
				send(fmt.Sprintf("action %d mode %d", action, mode), x, want, key, false)
				if action == 2 {
					noteUseCondition(t, m.movingBorderDriver, "if block 10 -55 11 air")
				}
			}
		}
		load := base
		load.action, load.mode = 2, 1
		send("load matching size", load, load, "load_success", true)
		noteUseCondition(t, m.movingBorderDriver, "if block 10 -55 11 gold_block")
		send("load unchanged", load, load, "load_success", false)
		noteUseCondition(t, m.movingBorderDriver, "if block 10 -55 11 gold_block")
		scan := base
		scan.action = 3
		set(`12 -50 15 structure_block[mode=corner]{name:"demo:entry",mode:"CORNER"}`)
		want := scan
		want.offset, want.size = [3]byte{1, 1, 1}, [3]byte{2, 4, 3}
		send("single corner", scan, want, "size_success", false)
		set(`6 -60 8 structure_block[mode=corner]{name:"demo:entry",mode:"CORNER"}`)
		want.offset, want.size = [3]byte{254, 252, 254}, [3]byte{5, 9, 6}
		send("two corners", scan, want, "size_success", false)
		set(`3 -58 13 structure_block[mode=corner]{name:"other:entry",mode:"CORNER"}`)
		send("foreign corner", scan, want, "size_success", false)
		set(`11 -52 12 structure_block[mode=corner]{name:"demo:entry",mode:"CORNER"}`)
		send("interior corner", scan, want, "size_success", false)
		for mode := int32(1); mode < 4; mode++ {
			scan.mode = mode
			send("non-save scan", scan, scan, "size_failure", false)
		}
		load.name = ":missing"
		send("missing load", load, load, "load_not_found", false)
		for i, name := range []string{"Bad Name", ""} {
			x := base
			x.action = int32(i + 1)
			x.name = name
			send("invalid action name", x, x, "invalid_structure_name", false)
		}
	})
}
