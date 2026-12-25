package blackbox

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// A command can equip a player in a slot that has no inventory window
// index. Check both the stored item and the observer's equipment update.
func TestPlayerBodyEquipmentParity(t *testing.T) {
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
			var packets []string
			b.observe = func(q conformance.Packet) {
				if q.ID != server.IDPlaySetEquipment {
					return
				}
				r := protocol.NewPacketReader(q.Data)
				id, e := r.VarInt()
				slot, f := r.Byte()
				it, g := readSlotBB(r)
				if e != nil || f != nil || g != nil || id != a.peer.EntityID || r.Remaining() != 0 {
					t.Fatalf("invalid observer equipment %x", q.Data)
				}
				packets = append(packets, fmt.Sprintf("%d=%s", slot, stackKey(it)))
			}
			a.extra = append(a.extra, server.IDPlayContainerContent, server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem)
			a.observe = func(q conformance.Packet) {
				switch q.ID {
				case server.IDPlaySetEquipment, server.IDPlayContainerContent, server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem:
					t.Fatalf("hidden equipment reached owner on %#x %x", q.ID, q.Data)
				}
			}

			// The wire slots follow helmet even though neither has a menu ID.
			check := func(slot string, wire int, item string, count int32, allowed bool, stored string) {
				t.Helper()
				status := "commands.item.entity.set.success.single"
				if !allowed {
					status = "commands.item.target.no_changed.known_item"
				}
				desc := item
				if count > 1 {
					desc += fmt.Sprintf(" %d", count)
				}
				a.command("item replace entity @s "+slot+" with "+desc, status)
				b.waitPlayerFrames("GearFrame", 2)
				path := "equipment." + strings.TrimPrefix(slot, "armor.") + ".id"
				if stored == "" {
					a.command("data get entity @s "+path, "arguments.nbtpath.nothing_found")
				} else {
					args := a.command("data get entity @s "+path, "commands.data.entity.query")
					if len(args) != 2 || mobKBComponentTextBB(args[1]) != fmt.Sprintf("%q", "minecraft:"+stored) {
						t.Fatalf("%s after %s got %v want %s", slot, item, args, stored)
					}
				}
				var want []string
				if allowed {
					var it server.ItemStack
					if stored != "" {
						id, ok := world.ItemID(stored)
						if !ok {
							t.Fatal(stored)
						}
						it = server.ItemStack{ID: id, Count: count}
					}
					want = []string{fmt.Sprintf("%d=%s", wire, stackKey(it))}
				}
				if !slices.Equal(packets, want) {
					t.Fatalf("%s after %s observer got %v want %v", slot, item, packets, want)
				}
				packets = nil
			}
			bodies := []string{"wolf_armor", "leather_horse_armor"}
			for _, metal := range strings.Fields("copper iron golden diamond netherite") {
				bodies = append(bodies, metal+"_horse_armor", metal+"_nautilus_armor")
			}
			for _, color := range strings.Fields("black blue brown cyan gray green light_blue light_gray lime magenta orange pink purple red white yellow") {
				bodies = append(bodies, color+"_carpet", color+"_harness")
			}
			for _, item := range bodies {
				check("armor.body", 6, item, 1, true, item)
			}
			for _, item := range []string{"moss_carpet", "pale_moss_carpet", "saddle", "iron_chestplate", "paper"} {
				check("armor.body", 6, item, 1, false, "yellow_harness")
			}
			check("saddle", 7, "saddle", 1, true, "saddle")
			a.command("execute if items entity @s saddle saddle", "commands.execute.conditional.pass_count")
			a.command("execute if items entity @s armor.* saddle", "commands.execute.conditional.fail")
			a.command("execute if items entity @s * saddle", "slot.unknown")
			check("armor.body", 6, "red_carpet", 6, true, "red_carpet")
			check("armor.body", 6, "red_carpet", 2, true, "red_carpet")
			check("saddle", 7, "paper", 1, false, "saddle")
			check("saddle", 7, "red_harness", 1, false, "saddle")
			check("saddle", 7, "air", 0, true, "")
			check("armor.body", 6, "air", 0, true, "")
			t.Logf("%d body items, saddle, rejected replacements and both clears", len(bodies))
		})
	}
}
