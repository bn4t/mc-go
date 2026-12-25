//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestMountEquipmentComponentParity(t *testing.T) {
	runRidingJumpBB(t, func(p *mobAirProbe) {
		t, c := p.t, p.client
		const (
			saddle = "010101002007470000000101010000a40b"
			body   = "010101002006470000000101010000a40b"
		)
		p.command("gamemode survival")
		for i, tc := range []struct {
			kind        string
			slot        int
			negativeAge bool
			item, wire  string
			accept      bool
		}{
			{"horse", 0, false, `stone[equippable={slot:"saddle"}]`, saddle, true},
			{"horse", 0, false, `stone[equippable={slot:"saddle",allowed_entities:[]}]`, "01010100200747000001010101010000a40b", false},
			{"horse", 0, false, `stone[equippable={slot:"saddle",allowed_entities:["horse","donkey"]}]`, "010101002007470000010342240101010000a40b", true},
			{"horse", 0, false, `stone[equippable={slot:"saddle",allowed_entities:"minecraft:camel"}]`, "0101010020074700000102130101010000a40b", false},
			{"horse", 0, false, `saddle[!equippable]`, "01e106000120", false},
			{"horse", 0, false, `stone[equippable={slot:"body"}]`, body, false},
			{"horse", 1, false, `stone[equippable={slot:"body"}]`, body, true},
			{"horse", 1, false, `stone[equippable={slot:"saddle"}]`, saddle, false},
			{"donkey", 1, false, `stone[equippable={slot:"body"}]`, body, true},
			{"donkey", 0, false, `stone[equippable={slot:"saddle"}]`, saddle, true},
			{"mule", 1, false, `stone[equippable={slot:"body"}]`, body, true},
			{"llama", 0, false, `stone[equippable={slot:"saddle"}]`, saddle, true},
			{"llama", 1, false, `stone[equippable={slot:"body"}]`, body, true},
			{"trader_llama", 1, false, `stone[equippable={slot:"body"}]`, body, true},
			{"camel", 0, false, `stone[equippable={slot:"saddle"}]`, saddle, true},
			{"camel", 1, false, `stone[equippable={slot:"body"}]`, body, true},
			{"camel", 0, false, `stone[equippable={slot:"saddle",allowed_entities:"minecraft:camel"}]`, "0101010020074700000102130101010000a40b", true},
			{"nautilus", 0, false, `stone[equippable={slot:"saddle"}]`, saddle, true},
			{"nautilus", 1, false, `stone[equippable={slot:"body"}]`, body, true},
			{"zombie_nautilus", 1, false, `stone[equippable={slot:"body"}]`, body, true},
			{"skeleton_horse", 1, false, `stone[equippable={slot:"body"}]`, body, true},
			{"zombie_horse", 1, false, `stone[equippable={slot:"body"}]`, body, true},
			{"horse", 0, false, `stone[equippable={slot:"saddle",equip_sound:"minecraft:entity.camel.dash",asset_id:"bay",camera_overlay:"shore",allowed_entities:["horse","trader_llama"],dispensable:0b,swappable:0b,damage_on_hurt:0b,equip_on_interact:1b,can_be_sheared:1b,shearing_sound:"minecraft:entity.horse.jump"}]`, "0101010020078602010d6d696e6563726166743a626179010f6d696e6563726166743a73686f726501034287010000000101e106", true},
			{"horse", 1, false, `stone[equippable={slot:"body",equip_sound:{sound_id:"dock:note"},shearing_sound:{sound_id:"dock:end",range:9.5f}}]`, "0101010020060009646f636b3a6e6f74650000000001010100000008646f636b3a656e640141180000", true},
			{"horse", 1, false, `iron_horse_armor[!equippable]`, "01860a000120", false},
			{"llama", 1, false, `red_carpet[!equippable]`, "01a304000120", false},
			{"horse", 1, false, `stone[equippable={slot:"body",allowed_entities:["llama","camel"]}]`, "01010100200647000001034e130101010000a40b", false},
			{"horse", 1, false, `stone[equippable={slot:"body",allowed_entities:"#can_wear_horse_armor"}]`, "01010100200647000001001e6d696e6563726166743a63616e5f776561725f686f7273655f61726d6f720101010000a40b", true},
			{"donkey", 0, false, `saddle`, "01e1060000", true},
			{"donkey", 1, false, `iron_horse_armor`, "01860a0000", false},
			{"horse", 0, true, `stone[equippable={slot:"saddle"}]`, saddle, true},
			{"horse", 1, true, `stone[equippable={slot:"body"}]`, body, true},
			{"donkey", 0, true, `stone[equippable={slot:"saddle"}]`, saddle, false},
			{"donkey", 1, true, `stone[equippable={slot:"body"}]`, body, true},
			{"llama", 0, true, `stone[equippable={slot:"saddle"}]`, saddle, true},
			{"llama", 1, true, `stone[equippable={slot:"body"}]`, body, true},
			{"trader_llama", 0, true, `stone[equippable={slot:"saddle"}]`, saddle, true},
			{"trader_llama", 1, true, `stone[equippable={slot:"body"}]`, body, true},
			{"camel", 0, true, `stone[equippable={slot:"saddle"}]`, saddle, false},
			{"camel", 1, true, `stone[equippable={slot:"body"}]`, body, true},
			{"camel_husk", 0, true, `stone[equippable={slot:"saddle"}]`, saddle, true},
			{"camel_husk", 1, true, `stone[equippable={slot:"body"}]`, body, true},
			{"nautilus", 0, true, `stone[equippable={slot:"saddle"}]`, saddle, false},
			{"nautilus", 1, true, `stone[equippable={slot:"body"}]`, body, false},
			{"zombie_nautilus", 0, true, `stone[equippable={slot:"saddle"}]`, saddle, true},
			{"zombie_nautilus", 1, true, `stone[equippable={slot:"body"}]`, body, true},
			{"skeleton_horse", 0, true, `stone[equippable={slot:"saddle"}]`, saddle, true},
			{"skeleton_horse", 1, true, `stone[equippable={slot:"body"}]`, body, true},
			{"zombie_horse", 0, true, `stone[equippable={slot:"saddle"}]`, saddle, true},
			{"zombie_horse", 1, true, `stone[equippable={slot:"body"}]`, body, true},
		} {
			p.command("clear @s")
			movingBorderReply(t, p.command("item replace entity @s hotbar.0 with "+tc.item), "commands.item.entity.set.success.single")
			extra := riderAdultBB
			if tc.negativeAge {
				extra += ",Age:-24000"
			}
			withJumpMountBB(p, i, tc.kind, extra, func(id int32) {
				window := int32(i + 1)
				var header protocol.Buffer
				header.VarInt(window)
				header.VarInt(0)
				header.Int(id)
				var opens []string
				// Two empty equipment cells, three rows, then the hotbar and the cursor.
				initial := fmt.Sprintf("%02x0126", window) + strings.Repeat("00", 29) + tc.wire + strings.Repeat("00", 9)
				var seen []string
				track := func(q conformance.Packet) {
					r := protocol.NewPacketReader(q.Data)
					switch q.ID {
					case server.LatestVersion().IDs.PlayMountScreenOpen:
						opens = append(opens, fmt.Sprintf("%x", q.Data))
					case server.IDPlayContainerContent:
						if n, _ := r.VarInt(); n == window && window > 0 {
							opens = append(opens, fmt.Sprintf("%x", q.Data))
						}
					case server.IDPlayContainerSlot:
						if n, _ := r.VarInt(); n == window && window > 0 {
							seen = append(seen, fmt.Sprintf("s%x", q.Data))
						}
					case server.IDPlaySetEquipment:
						if n, _ := r.VarInt(); n == id {
							raw, _ := r.Read(r.Remaining())
							seen = append(seen, fmt.Sprintf("e%x", raw))
						}
					}
				}
				sendRidingJumpBB(p, c.EntityID, 5, 0)
				waitInventoryFrames(p.entityReachProbe, track)
				p.query(id, track)
				if !slices.Equal(opens, []string{fmt.Sprintf("%x", header.Bytes()), initial}) || len(seen) != 0 {
					t.Fatalf("case %d %s opening %v, updates %v", i, tc.kind, opens, seen)
				}
				sendTradeClick(p.entityReachProbe, window, 1, tc.slot, 0, 2)
				waitInventoryFrames(p.entityReachProbe, track)
				gear := p.query(id, track)["equipment"]
				var want []string
				receipt := "commands.data.entity.query"
				if tc.accept {
					want = []string{fmt.Sprintf("s%02x0200%02x%s", window, tc.slot, tc.wire), fmt.Sprintf("s%02x03001d00", window), fmt.Sprintf("e%02x%s", 7-tc.slot, tc.wire)}
					receipt = "arguments.nbtpath.nothing_found"
					key := []string{"saddle", "body"}[tc.slot]
					cells, _ := gear.(map[string]any)
					stack, _ := cells[key].(map[string]any)
					item, _, _ := strings.Cut(tc.item, "[")
					if len(cells) != 1 || stack["id"] != "minecraft:"+item || fmt.Sprint(stack["count"]) != "1" {
						t.Fatalf("case %d %s equipment %v", i, tc.kind, gear)
					}
				} else if gear != nil {
					t.Fatalf("case %d %s unexpected equipment %v", i, tc.kind, gear)
				}
				if !slices.Equal(seen, want) {
					t.Fatalf("case %d %s packets %v, want %v", i, tc.kind, seen, want)
				}
				movingBorderReply(t, p.command("data get entity @s SelectedItem"), receipt)
				closePlacedBookMenu(t, c, window)
			})
		}
	})
}
