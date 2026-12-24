//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Placing a sign suggests the front even when the player is behind
// it. Applying a changed block entity suppresses the editor.
func TestSignPlacementWireParity(t *testing.T) {
	runMobAirProbe(t, "SignPlace", func(p *mobAirProbe) {
		t := p.t
		var seq int32
		for _, mode := range []string{"creative", "survival"} {
			p.command("gamemode " + mode)
			for i, tc := range []struct {
				kind            string
				hand, face, yaw int32
				data, restore   string
			}{
				{"oak_sign", 0, 1, 0, "", ""}, {"spruce_sign", 0, 1, 180, "", ""}, {"oak_sign", 0, 1, 41, "", ""}, {"acacia_sign", 1, 1, -90, "", ""},
				{"oak_hanging_sign", 0, 0, 0, "", ""}, {"bamboo_hanging_sign", 1, 0, 139, "", ""},
				{"oak_sign", 0, 2, 0, "", ""}, {"cherry_sign", 0, 3, 180, "", ""}, {"oak_sign", 1, 4, 90, "", ""}, {"oak_sign", 0, 5, -90, "", ""},
				{"oak_hanging_sign", 0, 2, 0, "", ""}, {"cherry_hanging_sign", 0, 3, 180, "", ""}, {"oak_hanging_sign", 1, 4, 90, "", ""}, {"oak_hanging_sign", 0, 5, -90, "", ""},
				{"oak_sign", 0, 1, 0, `[block_entity_data={id:"minecraft:sign",front_text:{messages:["one","b","c","d"]}}]`, "front"},
				{"oak_sign", 0, 1, 0, `[block_entity_data={id:"minecraft:sign"}]`, ""},
				{"oak_sign", 0, 1, 0, `[block_entity_data={id:"minecraft:sign",is_waxed:1b}]`, "waxed"},
				{"oak_sign", 0, 1, 0, `[block_entity_data={id:"minecraft:chest"}]`, ""},
				{"oak_sign", 0, 1, 0, `[block_state={rotation:"0"}]`, ""},
				{"oak_sign", 0, 1, 0, `[block_entity_data={id:"minecraft:sign",is_waxed:0b}]`, ""},
				{"spruce_sign", 0, 1, 0, `[block_entity_data={id:"minecraft:sign",front_text:{messages:["","","",""]}}]`, ""},
				{"oak_sign", 1, 1, 0, `[block_entity_data={id:"sign",is_waxed:1b}]`, "waxed"},
				{"oak_sign", 0, 1, 0, `[block_entity_data={id:"sign",extra:1}]`, "changed"},
				{"oak_sign", 0, 1, 0, `[block_entity_data={id:"sign",front_text:{messages:["bad"]}}]`, "changed"},
				{"spruce_hanging_sign", 0, 0, 0, `[block_entity_data={id:"minecraft:hanging_sign",back_text:{messages:["x","y","z","w"]}}]`, "back"},
			} {
				p.command("clear @s")
				p.command(fmt.Sprintf("tp @s 8.5 -60 2.5 %d 0", tc.yaw))
				p.command("fill 7 -60 -1 9 -58 1 air")
				p.command("setblock 8 -61 0 stone")
				if tc.face >= 2 {
					p.command("setblock 8 -61 0 air")
				}
				col := [6][3]int32{{8, -59, 0}, {8, -61, 0}, {8, -60, 1}, {8, -60, -1}, {9, -60, 0}, {7, -60, 0}}
				x, y, z := col[tc.face][0], col[tc.face][1], col[tc.face][2]
				p.command(fmt.Sprintf("setblock %d %d %d stone", x, y, z))
				slot := "weapon.mainhand"
				if tc.hand == 1 {
					slot = "weapon.offhand"
				}
				msg := p.command(fmt.Sprintf("item replace entity @s %s with minecraft:%s%s", slot, tc.kind, tc.data))
				movingBorderReply(t, msg, "commands.item.entity.set.success.single")
				seq++
				t.Logf("%s placement %d %s face %d hand %d", mode, i, tc.kind, tc.face, tc.hand)
				pos := [3]int32{8, -60, 0}
				editor := byte('1')
				var front, back [4]string
				waxed := false
				if mode == "creative" && tc.restore != "" {
					editor = '-'
					switch tc.restore {
					case "front":
						front = [4]string{"one", "b", "c", "d"}
					case "back":
						back = [4]string{"x", "y", "z", "w"}
					case "waxed":
						waxed = true
					}
				}
				expectSignClick(p, x, y, z, tc.hand, tc.face, seq, pos, editor)
				signTextReceipt(p, pos, seq+500, front, back, waxed)
				// Ownership must agree with what was actually sent.
				write := [4]string{"placed", tc.kind, "", ""}
				submitSignLines(p, pos, true, write, seq)
				if editor == '1' {
					front = write
				}
				signTextReceipt(p, pos, seq+600, front, back, waxed)
			}
		}
	})
}

// The same item in creative changes the sign only when the placer
// still has permission at the time of use.
func TestSignPlacementPermissionParity(t *testing.T) {
	const admin = "SignHost"
	const user = "SignGuest"
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3"}, map[string]string{"ops.json": opsJSONFor(admin, user)}, func(s *server.Server) {
		s.ViewDistance = 3
		s.OpsRequired = true
		s.SetOpLevel(admin, 4)
		s.SetOpLevel(user, 4)
	})
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			h := joinBoatViewer(t, ctx, host.addr, admin, 5.5)
			movingBorderReply(t, h.command("tick freeze"), "commands.tick.status.frozen")
			c := compactSaveOpen(t, ctx, host.addr, 776, user)
			placeNoteUsePlayer(t, ctx, c, [3]float64{8.5, -60, 2.5})
			h.command("gamemode creative " + user)
			h.command("setblock 8 -60 0 air")
			h.command("setblock 8 -61 0 stone")
			movingBorderReply(t, h.command(`item replace entity SignGuest weapon.mainhand with minecraft:oak_sign[block_entity_data={id:"minecraft:sign",is_waxed:1b}]`), "commands.item.entity.set.success.single")
			movingBorderReply(t, h.command("deop "+user), "commands.deop.success")
			var tap protocol.Buffer
			tap.VarInt(0)
			tap.Position(8, -61, 0)
			tap.VarInt(1)
			tap.Float(.5)
			tap.Float(1)
			tap.Float(.5)
			tap.Bool(false)
			tap.Bool(false)
			tap.VarInt(391)
			sendChatWirePacket(t, c, server.IDPlayUseItemOnSB, tap.Bytes())
			var open []byte
			waitNoteUsePacket(t, ctx, c, "guest placement", func(p conformance.Packet) bool {
				if p.ID == server.IDPlayOpenSignEditor {
					open = append(open, p.Data...)
				}
				if p.ID != server.IDPlayBlockChangedAck {
					return false
				}
				seq, err := protocol.NewPacketReader(p.Data).VarInt()
				return err == nil && seq == 391
			})
			var want protocol.Buffer
			want.Position(8, -60, 0)
			want.Bool(true)
			if !bytes.Equal(open, want.Bytes()) {
				t.Fatalf("guest sign editor %x want %x", open, want.Bytes())
			}
			signTextReceipt(&mobAirProbe{entityReachProbe: h}, [3]int32{8, -60, 0}, 392, [4]string{}, [4]string{}, false)
		})
	}
}

// In the offhand the block state comes from the used stack. A second
// click checks the installed rotation after the placement editor.
func TestOffhandSignRotationWireParity(t *testing.T) {
	runMobAirProbe(t, "SignRotation", func(p *mobAirProbe) {
		p.command("gamemode creative")
		p.command("tp @s 8.5 -60 2.5 0 0")
		p.command("setblock 8 -61 0 stone")
		at := [3]int32{8, -60, 0}
		for i, angle := range []string{"0", "4", "8", "12"} {
			seq := int32(i*2 + 1)
			p.command("clear @s")
			p.command("setblock 8 -60 0 air")
			movingBorderReply(p.t, p.command(`item replace entity @s weapon.offhand with minecraft:oak_sign[block_state={rotation:"`+angle+`"}]`), "commands.item.entity.set.success.single")
			expectSignClick(p, 8, -61, 0, 1, 1, seq, at, '1')
			noteUseCondition(p.t, p.movingBorderDriver, "if block 8 -60 0 minecraft:oak_sign[rotation="+angle+"]")
			p.command("clear @s")
			expectSignClick(p, 8, -60, 0, 0, 1, seq+1, at, "1001"[i])
		}
	})
}

// Check the typed item, rendered hover or exact error and cursor.
// A rejected replacement must leave the previous slot intact.
func TestBlockEntityItemArgumentParity(t *testing.T) {
	var reference [][]string
	runMobAirProbe(t, "SignArgs", func(p *mobAirProbe) {
		t := p.t
		p.command("gamemode creative")
		p.command("clear @s")
		var got [][]string
		for i, tc := range []struct{ raw, kind string }{
			{"{id:\"sign\"}", "minecraft:sign"},
			{"{id:\":sign\",is_waxed:1b}", "minecraft:sign"},
			{"{id:\"oak_sign\"}", ""},
			{"{id:77}", ""},
			{"{id:\"Not\" }", ""},
			{"{id:\"x y\"}", ""},
			{"{id:\"foo!\"}", ""},
			{"{a:1}", ""},
			{"{}", ""},
			{"42", ""},
			{"[1,2]", ""},
			{"\"abc\"", ""},
			{"{id:\"chest\",foo:1}", "minecraft:chest"},
			{"{id:\"sign\"},block_entity_data={id:\"hanging_sign\"}", ""},
			{"{id:\"sign\"},!block_entity_data", ""},
			{"{id:\"sign\",nested:{A:1b}}", "minecraft:sign"},
			{"'{id:\"minecraft:sign\",is_waxed:1b}'", "minecraft:sign"},
			{"'{id:\"sign\",front_text:{messages:[\"a\",\"b\",\"c\",\"d\"]}}'", "minecraft:sign"},
			{"'{}'", ""},
			{"'{id:2}'", ""},
			{"\"{id:sign}\"", "minecraft:sign"},
			{"\"true\"", ""},
			{"\"hello world\"", ""},
			{"\"{} zoo\"", ""},
			{"\" \"", ""},
			{"{id:\"Sign:foo\"}", ""},
			{"{id:\"bad:name\"}", ""},
			{"{id:\"minecraft:oak_sign\"}", ""},
		} {
			p.command("item replace entity @s weapon.mainhand with minecraft:stone")
			cmd := "item replace entity @s weapon.mainhand with minecraft:oak_sign[block_entity_data=" + tc.raw + "]"
			var lines []string
			for _, pkt := range p.command(cmd) {
				if pkt.ID != server.IDPlaySystemChatCB {
					continue
				}
				line := fmt.Sprintf("%#x:%s", pkt.ID, pkt.Data)
				if tree, ok := componentTree(line, true); ok && tree != "" {
					lines = append(lines, tree)
				}
			}
			if len(lines) == 0 {
				t.Fatalf("no reply to %s", cmd)
			}
			tag := p.query(p.client.EntityID, nil)
			inv, _ := tag["Inventory"].(nbt.List)
			if len(inv.Items) != 1 {
				t.Fatalf("%s inventory %#v", cmd, inv)
			}
			held, _ := inv.Items[0].(map[string]any)
			if held["Slot"] != int8(0) {
				t.Fatalf("%s slot %#v", cmd, held)
			}
			components, _ := held["components"].(map[string]any)
			data, _ := components["minecraft:block_entity_data"].(map[string]any)
			if tc.kind != "" {
				if held["id"] != "minecraft:oak_sign" || data["id"] != tc.kind || !strings.Contains(lines[0], "commands.item.entity.set.success.single") || !strings.Contains(lines[0], "minecraft:block_entity_data") {
					t.Fatalf("case %d %s: held %#v reply %s", i, cmd, held, lines)
				}
			} else if held["id"] != "minecraft:stone" || data != nil || !strings.Contains(lines[0], "arguments.item.component.") {
				t.Fatalf("case %d %s: held %#v reply %s", i, cmd, held, lines)
			}
			lines = append(lines, renderNBT(held, true))
			if reference != nil && !slices.Equal(reference[i], lines) {
				t.Errorf("case %d %s:\n%v\nwant %v", i, tc.raw, lines, reference[i])
			}
			got = append(got, lines)
		}
		if reference == nil {
			reference = got
		}
	})
}
