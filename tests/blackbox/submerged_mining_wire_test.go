//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSubmergedMiningWireParity(t *testing.T) {
	const player, watcher = "WetMiner", "WetView"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(player, watcher)}, nil)
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			m := openMiningProbe(t, host.addr, player, watcher)
			d := m.movingBorderDriver
			age := m.age()
			m.initClock()
			set := func(y int, block string) {
				t.Helper()
				movingBorderReply(t, d.command(fmt.Sprintf("setblock 0 %d 1 %s", y, block)), "commands.setblock.success")
				noteUseCondition(t, d, fmt.Sprintf("if block 0 %d 1 %s", y, block))
				noteUseCondition(t, d, "if entity @s[nbt={OnGround:1b}]")
			}
			attr := func(name, value string) {
				t.Helper()
				movingBorderReply(t, d.command("attribute @s minecraft:"+name+" base set "+value), "commands.attribute.base_value.set.success")
			}
			equip := func(slot, stack string, attrID int32, effective, want string) {
				t.Helper()
				m.frames(5)
				noteUseFence(t, m.ctx, m.view, fmt.Sprintf("drain-%d", d.serial), func(conformance.Packet) {})
				movingBorderReply(t, d.command("item replace entity @s "+slot+" with "+stack), "commands.item.entity.set.success.single")
				noteUseCondition(t, d, "if items entity @s "+slot+" "+stack)
				m.frames(6)
				attrName := map[int32]string{24: "mining_efficiency", 34: "submerged_mining_speed"}[attrID]
				m.expectMiningAttribute(attrName, effective)
				var got []string
				noteUseFence(t, m.ctx, m.view, fmt.Sprintf("after-%d", d.serial), func(p conformance.Packet) {
					if p.ID != server.IDPlayUpdateAttributes {
						return
					}
					r := protocol.NewPacketReader(p.Data)
					actor, a := r.VarInt()
					n, b := r.VarInt()
					if a != nil || b != nil || n < 0 || n > 256 {
						t.Fatal("bad attribute header")
					}
					for range n {
						attr, a := r.VarInt()
						base, b := r.Double()
						count, c := r.VarInt()
						if a != nil || b != nil || c != nil || count < 0 || count > 128 {
							t.Fatal("bad attribute")
						}
						row := fmt.Sprintf("%g", base)
						for range count {
							key, a := r.String()
							amount, b := r.Double()
							op, c := r.Byte()
							if a != nil || b != nil || c != nil {
								t.Fatal("bad modifier")
							}
							row += fmt.Sprintf(" %s %g %d", key, amount, op)
						}
						if actor == m.client.EntityID && attr == attrID {
							got = append(got, row)
						}
					}
					if r.Remaining() != 0 {
						t.Fatal("trailing attributes")
					}
				})
				if len(got) != 1 || got[0] != want {
					t.Errorf("%s attribute %d got %q want %q", stack, attrID, got, want)
				}
			}
			attr("block_break_speed", "7.5")
			m.checkSpeed("dry", 5)
			set(-1, "water")
			m.checkSpeed("feet", 5)
			set(0, "water[level=3]")
			m.checkSpeed("low surface", 5)
			set(0, "water[level=2]")
			m.checkSpeed("high surface", 1)
			set(0, "water")
			m.checkSpeed("source", 1)
			attr("submerged_mining_speed", "0.6")
			m.checkSpeed("submerged override", 3)
			attr("submerged_mining_speed", "0.2")
			equip("armor.head", "iron_helmet[enchantments={aqua_affinity:1}]", 34, "1", "0.2 minecraft:enchantment.aqua_affinity/head 4 2")
			m.checkSpeed("aqua affinity", 5)
			equip("armor.head", "iron_helmet", 34, "0.2", "0.2")
			m.checkSpeed("plain helmet", 1)
			set(0, "air")
			attr("block_break_speed", "1")
			equip("weapon.mainhand", "stone_shovel[enchantments={efficiency:2}]", 24, "5", "0 minecraft:enchantment.efficiency/mainhand 5 0")
			m.checkSpeed("efficiency equipped", 6)
			equip("weapon.mainhand", "stone_shovel", 24, "0", "0")
			m.checkSpeed("plain shovel", 2)
			m.expectAge(age)
		})
	}
}
