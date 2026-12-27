//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Observe the paired stack and the pending tracker update in one
// window. A frozen world can still flush the latter before the first
// physics step. Subsequent data loads each queue one more update.
func TestProjectileItemParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		const shot = "@e[tag=StackProbe,limit=1]"
		type stack struct{ data, slot string }
		for _, row := range []struct{ kind, item, id string }{
			{"fireball", "fire_charge", "e009"},
			{"small_fireball", "fire_charge", "e009"},
			{"snowball", "snowball", "9408"},
			{"egg", "egg", "a408"},
			{"experience_bottle", "experience_bottle", "df09"},
			{"ender_pearl", "ender_pearl", "f808"},
			{"splash_potion", "splash_potion", "a90a"},
			{"lingering_potion", "lingering_potion", "ac0a"},
		} {
			plain := func(name, id string) stack {
				return stack{fmt.Sprintf("{count:1,id:\"minecraft:%s\"}", name), "080701" + id + "0000ff"}
			}
			fallback := plain(row.item, row.id)
			coal := plain("coal", "9c07")
			for i, tc := range []struct {
				tail  string
				first stack
			}{
				{"", fallback}, {",item:{id:apple}", fallback}, {",Item:{id:air}", fallback},
				{",Item:{id:no_such_item}", fallback}, {",Item:{id:apple}", plain("apple", "9907")},
				{",Item:{id:diamond,count:0}", plain("diamond", "9e07")}, {",Item:{id:coal,count:100}", coal},
				{",Item:{id:apple,count:4}", plain("apple", "9907")},
				{",Item:{id:apple,count:4,components:{'minecraft:custom_data':{probe:6}}}", stack{`{components:{"minecraft:custom_data":{probe:6}},count:1,id:"minecraft:apple"}`, "08070199070100000a03000570726f62650000000600ff"}},
				{",Item:{id:splash_potion,count:3,components:{'minecraft:potion_contents':{potion:'minecraft:swiftness'}}}", stack{`{components:{"minecraft:potion_contents":{potion:"minecraft:swiftness"}},count:1,id:"minecraft:splash_potion"}`, "080701a90a010033010d000000ff"}},
			} {
				label := fmt.Sprintf("%s case %d", row.kind, i)
				var id int32
				var meta []string
				c.observe = func(q conformance.Packet) {
					switch q.ID {
					case server.IDPlaySpawnEntity:
						sp, ok := dfDecodeSpawn(q.Data)
						if !ok || id != 0 || sp.typ != mustEType(t, row.kind) || sp.data != 0 {
							t.Fatal(label, "spawn", sp)
						}
						id = sp.eid
					case server.IDPlayEntityMetadata:
						r := protocol.NewPacketReader(q.Data)
						if n, _ := r.VarInt(); n != 0 && n == id {
							data, _ := r.Read(r.Remaining())
							// Fireballs can also mark the base on-fire flag during
							// this window. Isolate the item entry from that update.
							if row.item == "fire_charge" {
								data = bytes.TrimPrefix(data, []byte{0, 0, 1})
								if bytes.Equal(data, []byte{0xff}) {
									return
								}
							}
							meta = append(meta, fmt.Sprintf("%x", data))
						}
					}
				}
				check := func(want stack, first bool) {
					t.Helper()
					c.advance(1)
					c.now()
					if id <= 0 {
						t.Fatal(label, "missing shot")
					}
					relData(t, c, "data get entity "+shot+" Item", want.data)
					expected := []string{want.slot}
					if first {
						expected = append(expected, want.slot)
					}
					if !slices.Equal(meta, expected) {
						t.Fatalf("%s wanted %v, got %v", label, expected, meta)
					}
					meta = nil
				}
				c.command("summon "+row.kind+" 8.5 146.5 8.5 {Tags:[StackProbe],Motion:[0.125d,0d,0d],acceleration_power:0d"+tc.tail+"}", "commands.summon.success")
				check(tc.first, true)
				c.command("data merge entity "+shot+" {Motion:[0.25d,0d,0d]}", "commands.data.entity.modified")
				check(tc.first, false)
				c.command("data modify entity "+shot+" Item set value {id:coal,count:5}", "commands.data.entity.modified")
				check(coal, false)
				c.command("data remove entity "+shot+" Item", "commands.data.entity.modified")
				check(fallback, false)
				c.observe = nil
				c.command("kill "+shot, "commands.kill.success.single")
			}
		}
	})
}
