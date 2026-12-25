//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A command can put animal equipment on a player. Only the effective
// slot matters, and the hidden equipment slots have no owner menu cell.
func TestPlayerEquipmentOverrideParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Wearer", "Tailor")}, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 4 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			join := func(name string, x float64) *combatClock {
				c := &combatClock{t: t, peer: openChatTestPeer(t, host.addr, name)}
				c.freezeAt(4, x, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
				return c
			}
			a := join("Wearer", 6.5)
			a.command("gamerule spawn_mobs false", "commands.gamerule.set")
			a.command("scoreboard objectives add GearFrame minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			a.waitForEntityTicks([2]int32{0, 0})
			b := join("Tailor", 10.5)
			// A new observer may not have a play-time score until the
			// first player tick. Count that tick on the established peer
			// before requiring three measured observer ticks.
			a.waitPlayerFrames("GearFrame", 1)
			b.waitPlayerFrames("GearFrame", 3)
			a.now()
			var seen []string
			b.observe = func(q conformance.Packet) {
				if q.ID != server.IDPlaySetEquipment {
					return
				}
				r := protocol.NewPacketReader(q.Data)
				id, _ := r.VarInt()
				data, _ := r.Read(r.Remaining())
				if id == a.peer.EntityID {
					seen = append(seen, fmt.Sprintf("%x", data))
				}
			}
			a.extra = append(a.extra, server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlayContainerContent, server.IDPlaySetCursorItem)
			var own []string
			watch := func(q conformance.Packet) {
				switch q.ID {
				case server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlayContainerContent, server.IDPlaySetCursorItem, server.IDPlaySetEquipment:
					own = append(own, fmt.Sprintf("%02x/%x", q.ID, q.Data))
				}
			}
			a.observe = watch
			revision := 1
			for i, tc := range []struct{ slot, item, wire string }{
				{"armor.head", `stone[equippable={slot:"saddle"}]`, "05010101002007470000000101010000a40b"},
				{"armor.head", `iron_helmet[!equippable]`, "0501e207000120"},
				{"armor.chest", `stone[equippable={slot:"chest"}]`, "04010101002003470000000101010000a40b"},
				{"armor.chest", `stone[equippable={slot:"head"}]`, ""},
				{"armor.chest", `iron_chestplate[!equippable]`, ""},
				{"armor.chest", `stone[equippable={slot:"chest",allowed_entities:[]}]`, "0401010100200347000001010101010000a40b"},
				{"armor.legs", `stone[equippable={slot:"legs"}]`, "03010101002002470000000101010000a40b"},
				{"armor.legs", `iron_leggings[equippable={slot:"chest"}]`, ""},
				{"armor.feet", `stone[equippable={slot:"feet"}]`, "02010101002001470000000101010000a40b"},
				{"armor.feet", `iron_boots[!equippable]`, ""},
				{"armor.body", `stone[equippable={slot:"body"}]`, "06010101002006470000000101010000a40b"},
				{"armor.body", `stone[equippable={slot:"saddle"}]`, ""},
				{"armor.body", `red_carpet[!equippable]`, ""},
				{"armor.body", `stone[equippable={slot:"body",allowed_entities:"#can_wear_horse_armor"}]`, "0601010100200647000001001e6d696e6563726166743a63616e5f776561725f686f7273655f61726d6f720101010000a40b"},
				{"saddle", `stone[equippable={slot:"saddle"}]`, "07010101002007470000000101010000a40b"},
				{"saddle", `saddle[!equippable]`, ""},
				{"saddle", `stone[equippable={slot:"saddle",allowed_entities:"#minecraft:can_equip_saddle"}]`, "0701010100200747000001001a6d696e6563726166743a63616e5f65717569705f736164646c650101010000a40b"},
				{"saddle", `stone[equippable={slot:"saddle",allowed_entities:[]}]`, "0701010100200747000001010101010000a40b"},
				{"saddle", `stone[equippable={slot:"saddle",equip_sound:"minecraft:entity.camel.dash",asset_id:"bay",camera_overlay:"shore",allowed_entities:["horse","trader_llama"],dispensable:0b,swappable:0b,damage_on_hurt:0b,equip_on_interact:1b,can_be_sheared:1b,shearing_sound:"minecraft:entity.horse.jump"}]`, "070101010020078602010d6d696e6563726166743a626179010f6d696e6563726166743a73686f726501034287010000000101e106"},
				{"weapon.mainhand", `stone[equippable={slot:"saddle"}]`, "00010101002007470000000101010000a40b"},
				{"weapon.offhand", `stone[equippable={slot:"chest"}]`, "01010101002003470000000101010000a40b"},
				{"armor.chest", `iron_sword[equippable={slot:"chest",swappable:0b}]`, "0401bf0701002003470000000100010000a40b"},
				{"armor.body", `stone[equippable={slot:"body",equip_sound:{sound_id:"dock:note"},shearing_sound:{sound_id:"dock:end",range:9.5f}}]`, "060101010020060009646f636b3a6e6f74650000000001010100000008646f636b3a656e640141180000"},
				{"armor.body", `elytra[equippable={slot:"body"}]`, "0601fa0601002006470000000101010000a40b"},
				{"saddle", `saddle[equippable={slot:"body"}]`, ""},
			} {
				check := func(item, wire string, refused bool) {
					t.Helper()
					seen, own = nil, nil
					key := "commands.item.entity.set.success.single"
					if refused {
						key = "commands.item.target.no_changed.known_item"
					}
					a.command("item replace entity @s "+tc.slot+" with "+item, key)
					a.waitPlayerFrames("GearFrame", 2)
					b.waitPlayerFrames("GearFrame", 2)
					var wearer, observer []string
					if wire != "" {
						observer = []string{wire}
						if cell, ok := map[string]int{
							"weapon.mainhand": 36, "weapon.offhand": 45, "armor.head": 5,
							"armor.chest": 6, "armor.legs": 7, "armor.feet": 8,
						}[tc.slot]; ok {
							revision++
							wearer = []string{fmt.Sprintf("14/00%02x00%02x%s", revision, cell, wire[2:])}
						}
					}
					if !slices.Equal(own, wearer) || !slices.Equal(seen, observer) {
						t.Fatalf("case %d %s %s wearer %v, observer %v, want %v and %v", i, tc.slot, item, own, seen, wearer, observer)
					}
				}
				check(tc.item, tc.wire, tc.wire == "")
				clear := ""
				if tc.wire != "" {
					clear = tc.wire[:2] + "00"
				}
				check("air", clear, false)
			}
		})
	}
}
