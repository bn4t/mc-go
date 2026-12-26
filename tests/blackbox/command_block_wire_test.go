//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func commandBlockEditBody(pos [3]int32, command string, mode int32, flags byte) []byte {
	var b protocol.Buffer
	b.Position(pos[0], pos[1], pos[2])
	editorString(&b, command)
	b.VarInt(mode)
	b.Byte(flags)
	return b.Bytes()
}

func TestCommandBlockFramingParity(t *testing.T) {
	pos := [3]int32{33554431, 2047, -33554432}
	empty := commandBlockEditBody(pos, "", 0, 0)
	body := func(text string, mode int32) []byte { return commandBlockEditBody(pos, text, mode, 255) }
	field := func(data ...byte) []byte { return append(bytes.Clone(empty[:9]), data...) }
	editorFrames(t, server.IDPlaySetCommandBlockSB, "set_command_block", "ServerboundSetCommandBlockPacket", []editorFrame{
		{"empty", nil, -1},
		{"partial-position", empty[:7], -1},
		{"no-length", empty[:8], -1},
		{"negative-length", append(bytes.Clone(empty[:8]), 255, 255, 255, 255, 15), -1},
		{"short-command", append(bytes.Clone(empty[:8]), 3, 'X', 'Y'), -1},
		{"no-mode", empty[:9], -1},
		{"short-mode", field(128), -1},
		{"negative-mode", body("", -1), -1},
		{"first-unknown-mode", body("", 3), -1},
		{"last-unknown-mode", body("", 2147483647), -1},
		{"long-mode", field(128, 128, 128, 128, 128, 0, 0), -1},
		{"redundant-mode", field(130, 128, 128, 128, 0, 255), 0},
		{"no-flags", empty[:10], -1},
		{"limit", body(strings.Repeat("a", 32765)+"💠", 1), 0},
		{"supplementary-over", body(strings.Repeat("💠", 16384), 1), -1},
		{"byte-limit", body(strings.Repeat("漢", 32767), 2), 0},
		{"byte-limit-over", body(strings.Repeat("漢", 32767)+"x", 2), -1},
		{"trailing", append(empty, 1, 2), 2},
	})
}

func TestCommandBlockPacketParity(t *testing.T) {
	runEntityReach(t, "EditBlock", func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		pos := [3]int32{12, -60, 10}
		m.command(`setblock 12 -60 10 command_block[facing=east]{LastOutput:"first",LastExecution:12L,SuccessCount:7,Command:"say seed",CustomName:"Keeper"}`)
		initial := editorBlockTag(m, pos, nil)
		if initial["Command"] != "say seed" || initial["SuccessCount"] != int32(7) || initial["LastOutput"] != "first" {
			t.Fatalf("seed %v", initial)
		}
		waitInventoryFrames(m, func(conformance.Packet) {})
		// The first 24 rows visit all three modes for every combination of
		// tracking, conditional and automatic. Leave the world frozen to inspect
		// conditionMet when the edit schedules execution.
		for i := range 38 {
			mode := int32(i % 3)
			flags := byte(i / 3)
			cmd := fmt.Sprintf("say run%d", i)
			switch i {
			case 24, 25:
				mode, flags, cmd = 2, 1, "say run"
			case 26:
				flags, cmd = 1, ""
			case 27:
				flags, cmd = 0xff, " "
			case 28:
				flags, cmd = 0xf8, "say A\u0000B💠"
			case 29:
				flags, cmd = 0x80, strings.Repeat("漢", 21845)
			case 30:
				flags, cmd = 0x8c, strings.Repeat("a", 32765)+"💠"
			case 31:
				m.command("gamerule command_blocks_work false")
			case 34:
				m.command("gamerule command_blocks_work true")
			}
			var replies commandEditorReplies
			var states []conformance.Packet
			watch := func(p conformance.Packet) {
				replies.observe(p)
				switch p.ID {
				case server.IDPlayBlockUpdateCB, server.LatestVersion().IDs.PlaySectionBlocksUpdate:
					if len(appendNoteUseUpdate(t, nil, p, pos)) > 0 {
						states = append(states, p)
					}
				case server.IDPlayBlockEntityData:
					x, y, z, err := protocol.NewPacketReader(p.Data).Position()
					if err != nil || pos == [3]int32{x, y, z} {
						t.Fatalf("edit %d unexpected block entity data", i)
					}
				}
			}
			sendChatWirePacket(t, m.client, server.IDPlaySetCommandBlockSB, commandBlockEditBody(pos, cmd, mode, flags))
			got := editorBlockTag(m, pos, watch)
			waitInventoryFrames(m, watch)
			replies.success(t, cmd, i < 31 || i >= 34)
			var met int8
			if i >= 13 && i <= 18 || i == 37 {
				met = 1
			}
			want := map[string]any{
				"Command": cmd, "CustomName": "Keeper", "LastExecution": int64(12), "SuccessCount": int32(0),
				"TrackOutput": int8(flags & 1), "UpdateLastExecution": int8(1), "auto": int8((flags >> 2) & 1),
				"components": map[string]any{}, "conditionMet": met, "powered": int8(0),
			}
			if !reflect.DeepEqual(got, want) {
				value, _ := got["Command"].(string)
				delete(got, "Command")
				t.Fatalf("edit %d got %v command %d bytes, want %d", i, got, len(value), len(cmd))
			}
			// Registry states measured with facing=east, indexed by the wire mode.
			state := [3]int32{14836, 14824, 9975}[mode]
			if flags&2 != 0 {
				state -= 6
			}
			var update protocol.Buffer
			update.Position(pos[0], pos[1], pos[2])
			update.VarInt(state)
			if len(states) != 1 || states[0].ID != server.IDPlayBlockUpdateCB || !bytes.Equal(states[0].Data, update.Bytes()) {
				t.Fatalf("edit %d got %d updates, want state %d", i, len(states), state)
			}
		}
	})
}

func TestCommandBlockPermissionParity(t *testing.T) {
	runEditorPermissions(t, func(m *entityReachProbe, actors []editorActor) {
		t := m.t
		pos := [3]int32{12, -60, 10}
		m.command(`setblock 12 -60 10 command_block{Command:"seed"}`)
		if tag := editorBlockTag(m, pos, nil); tag["Command"] != "seed" {
			t.Fatal("missing seed")
		}
		waitInventoryFrames(m, func(conformance.Packet) {})
		text := "seed"
		apply := func(a editorActor, target [3]int32, mode string, allowed bool) {
			t.Helper()
			value := a.name + " " + mode
			var replies commandEditorReplies
			sendChatWirePacket(t, a.client, server.IDPlaySetCommandBlockSB, commandBlockEditBody(target, value, 2, 1))
			editorReceipt(t, a.client, replies.observe)
			tag := editorBlockTag(m, pos, nil)
			switch {
			case !allowed:
				replies.check(t, "advMode.notAllowed", "")
			case target != pos:
				replies.check(t, "", "")
			default:
				text = value
				replies.success(t, text, true)
			}
			if tag["Command"] != text {
				t.Fatalf("%s %s target %v got %v want %q", a.name, mode, target, tag["Command"], text)
			}
		}
		for _, a := range actors {
			for _, target := range [][3]int32{pos, {10, -60, 10}, {-33554432, 2047, 33554431}} {
				apply(a, target, "creative", a.level >= 2)
			}
		}
		for _, mode := range []string{"survival", "adventure", "spectator", "creative"} {
			movingBorderReply(t, m.command("gamemode "+mode), "commands.gamemode.success.self")
			noteUseCondition(t, m.movingBorderDriver, "if entity @s[gamemode="+mode+"]")
			apply(actors[0], pos, mode, mode == "creative")
		}
	})
}
