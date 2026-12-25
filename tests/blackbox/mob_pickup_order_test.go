package blackbox

import (
	"fmt"
	"math"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestMobPickupOrderParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "survival", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Pickup")}, func(s *server.Server) { s.GameMode = server.GameModeSurvival; s.ViewDistance = 4 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "Pickup")
			c := &combatClock{t: t, peer: peer}
			if err := peer.SendPacket(server.IDPlayClientInfoSB, clientInformationBody(4)); err != nil {
				t.Fatal(err)
			}
			c.freeze()
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("gamerule minecraft:mob_griefing true", "commands.gamerule.set")
			c.command("tp @s 0.5 -50 0.5", "commands.teleport.success.location.single")
			c.command("difficulty normal", "")
			start := c.age

			// Each row pairs the two possible orders for a cube and a piglin.
			// The final row starts outside pickup reach and crosses into it.
			type trial struct {
				kind, stack, slot        string
				wireSlot                 byte
				x, z, off                float64
				count, delay             int
				mob, item                int32
				taken, equipped, removed int
			}
			var cases [16]trial
			for i := range cases {
				q := &cases[i]
				q.x, q.z = float64(-12+i%4*8)+.5, float64(6+i/4*7)+.5
				q.kind, q.stack, q.slot, q.wireSlot = "sulfur_cube", "stone", "body", 6
				if i%4 >= 2 {
					q.kind, q.stack, q.slot, q.wireSlot = "piglin", "gold_ingot", "offhand", 1
				}
				q.count = 1
				if i >= 8 {
					q.count = 3
				}
				q.delay = [4]int{1, 2, 1, 0}[i/4]
				if i >= 12 {
					q.off = 1.7
				}
			}
			items := map[int32]int{}
			mobs := map[int32]int{}
			itemType, _ := server.EntityTypeID("item")
			c.observe = func(p conformance.Packet) {
				tick := int(c.age - start)
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlaySpawnEntity:
					a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
					if !ok || a.eid <= 0 || tick != 0 || a.y != -50 {
						t.Fatalf("unexpected spawn at %d: %x", tick, p.Data)
					}
					for i := range cases {
						q := &cases[i]
						if a.z != q.z {
							continue
						}
						kind, _ := server.EntityTypeID(q.kind)
						if a.typ == kind && a.x == q.x && q.mob == 0 {
							q.mob = a.eid
							mobs[a.eid] = i
							return
						}
						if a.typ == itemType && math.Abs(a.x-q.x-q.off) < 1e-12 && q.item == 0 {
							q.item = a.eid
							items[a.eid] = i
							return
						}
					}
					t.Fatalf("unmatched entity %+v", a)
				case server.IDPlayTakeItem:
					item, a := r.VarInt()
					mob, b := r.VarInt()
					n, d := r.VarInt()
					i, ok := items[item]
					if a != nil || b != nil || d != nil || n != 1 || !ok || mob <= 0 || mob != cases[i].mob || r.Remaining() != 0 || cases[i].taken != 0 || tick == 0 {
						t.Fatalf("bad collection %x at %d", p.Data, tick)
					}
					cases[i].taken = tick
				case server.IDPlaySetEquipment:
					id, a := r.VarInt()
					slot, b := r.Byte()
					held, d := readSlotBB(r)
					i, ok := mobs[id]
					if a != nil || b != nil || d != nil || !ok || r.Remaining() != 0 || cases[i].equipped != 0 || tick == 0 {
						t.Fatalf("bad equipment %x at %d", p.Data, tick)
					}
					q := &cases[i]
					want, _ := world.ItemID(q.stack)
					if slot != q.wireSlot || held != (server.ItemStack{ID: want, Count: 1}) {
						t.Fatalf("unexpected slot %d stack %+v on %d", slot, held, id)
					}
					q.equipped = tick
				case server.IDPlayRemoveEntity:
					n, err := r.VarInt()
					if err != nil || n <= 0 || n > 16 {
						t.Fatalf("bad removal header %x", p.Data)
					}
					for range n {
						id, err := r.VarInt()
						i, ok := items[id]
						if err != nil || !ok || cases[i].removed != 0 || tick == 0 {
							t.Fatalf("bad removal %x at %d", p.Data, tick)
						}
						cases[i].removed = tick
					}
					if r.Remaining() != 0 {
						t.Fatalf("trailing removal data %x", p.Data)
					}
				}
			}
			for i, q := range cases {
				mx := 0.
				if q.off != 0 {
					mx = -.4
				}
				mob := fmt.Sprintf("summon %s %.1f -50 %.1f {Tags:[\"order%d\"],NoAI:1b,NoGravity:1b,CanPickUpLoot:1b,IsImmuneToZombification:1b}", q.kind, q.x, q.z, i)
				drop := fmt.Sprintf("summon item %.1f -50 %.1f {Tags:[\"food%d\"],NoGravity:1b,Motion:[%.1fd,0d,0d],PickupDelay:%ds,Item:{id:\"minecraft:%s\",count:%d}}", q.x+q.off, q.z, i, mx, q.delay, q.stack, q.count)
				if i%2 == 1 {
					mob, drop = drop, mob
				}
				c.command(mob, "commands.summon.success")
				c.command(drop, "commands.summon.success")
			}
			deadline := time.Now().Add(12 * time.Second)
			for len(mobs) != 16 || len(items) != 16 {
				if time.Now().After(deadline) {
					t.Fatalf("paired %d mobs and %d items", len(mobs), len(items))
				}
				if c.now() != start {
					t.Fatal("world moved during spawn pairing")
				}
			}
			read := func(tag string) map[string]any {
				t.Helper()
				a := c.command("data get entity @e[tag="+tag+",limit=1]", "commands.data.entity.query")
				if len(a) != 2 {
					t.Fatalf("missing %s", tag)
				}
				r := snbtReader{s: mobKBComponentTextBB(a[1])}
				m, ok := r.value().(map[string]any)
				if !ok || r.truncated {
					t.Fatalf("bad data for %s", tag)
				}
				return m
			}
			for step := 1; step <= 4; step++ {
				c.advance(1)
				for i, q := range cases {
					m := read(fmt.Sprintf("order%d", i))
					gear, _ := m["equipment"].(map[string]any)
					ch, _ := m["drop_chances"].(map[string]any)
					hold, _ := gear[q.slot].(map[string]any)
					take := max(q.delay, 1)
					if i%2 == 0 {
						take++
					}
					if (q.mob < q.item) != (i%2 == 0) {
						t.Fatalf("unexpected entity order %d %d", q.mob, q.item)
					}
					left := q.count
					if step < take {
						if len(gear)+len(ch) != 0 {
							t.Fatalf("premature pickup case %d step %d: %v %v", i, step, gear, ch)
						}
					} else {
						left--
						if len(gear) != 1 || len(ch) != 1 || ch[q.slot] != float64(2) || hold["id"] != "minecraft:"+q.stack || hold["count"] != float64(1) {
							t.Fatalf("case %d step %d equipment %v drop chances %v", i, step, gear, ch)
						}
					}
					if left > 0 {
						tag := read(fmt.Sprintf("food%d", i))
						item, _ := tag["Item"].(map[string]any)
						if item["count"] != float64(left) || item["id"] != "minecraft:"+q.stack || tag["Age"] != float64(step) || tag["PickupDelay"] != float64(max(q.delay-step, 0)) {
							t.Fatalf("case %d at %d stack %v age %v delay %v", i, step, item, tag["Age"], tag["PickupDelay"])
						}
					}
				}
			}
			if c.now() != start+4 {
				t.Fatal("world advanced outside the fixture")
			}
			for i, q := range cases {
				take := max(q.delay, 1)
				if i%2 == 0 {
					take++
				}
				gone := 0
				if q.count == 1 {
					gone = take
					if q.kind == "sulfur_cube" && q.item < q.mob {
						gone++
					}
				}
				if q.taken != take || q.equipped != take+1 || q.removed != gone {
					t.Fatalf("case %d got %+v want take %d equip %d removal %d", i, q, take, take+1, gone)
				}
			}
		})
	}
}
