package blackbox

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestDroppedStackDataParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{
		"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0",
	}, map[string]string{"ops.json": opsJSONFor("Pickup")}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
		s.ViewDistance = 4
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "Pickup")
			c := &combatClock{t: t, peer: peer}
			c.freezeAt(4, .5, -50, 15.5, map[[2]int32]bool{{-1, 0}: true, {0, 0}: true, {-1, 1}: true, {0, 1}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("gamerule minecraft:mob_griefing true", "commands.gamerule.set")

			c.command("difficulty normal", "")

			c.waitForEntityTicks([2]int32{-1, 0}, [2]int32{0, 0}, [2]int32{-1, 1}, [2]int32{0, 1})
			c.extra = []int32{server.IDPlayEntityUpdatePos}
			const size = 16
			before := [size]int{4, 1, 1, 99, 1, 1, 1, 98, 2, 3, 4, 5, 6, 7, 8, 9}
			after := [size]int{4, 4, 1, 99, 1, 1, 7, 98, 0, 0, 0, 0, 0, 0, 15, 9}
			inputs := [size]string{"4", "0", "100", "99", "-1s", "\"3\"", "0.5d", "98.5f", "2", "3", "4", "5", "6", "7", "8", "9"}
			var packets [size][]string
			ids := map[int32]int{}
			position := func(i int) (float64, float64) { return float64(-12+i%4*8) + .5, float64(6+i/4*7) + .5 }
			sel := func(i int) string { return fmt.Sprintf("@e[type=item,tag=dy%d,limit=1]", i) }
			item, _ := server.EntityTypeID("item")
			c.observe = func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlaySpawnEntity:
					a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
					if !ok {
						t.Fatal("short spawn")
					}
					if a.typ != item || a.y != -50 {
						return
					}
					for i := range size {
						x, z := position(i)
						if a.x == x && a.z == z {
							ids[a.eid] = i
							packets[i] = append(packets[i], "spawn")
						}
					}
				case server.IDPlayEntityMetadata, server.IDPlayEntityUpdatePos, server.IDPlayRemoveEntity:
					r := protocol.NewPacketReader(p.Data)
					if p.ID == server.IDPlayRemoveEntity {
						count, err := r.VarInt()
						if err != nil || count != 1 {
							t.Fatalf("unexpected removal %x", p.Data)
						}
					}
					id, err := r.VarInt()
					if err != nil {
						t.Fatalf("missing id %x", p.Data)
					}
					i, ok := ids[id]
					if !ok {
						return
					}
					tail := p.Data[len(p.Data)-r.Remaining():]
					switch p.ID {
					case server.IDPlayEntityMetadata:
						packets[i] = append(packets[i], fmt.Sprintf("data %x", tail))
					case server.IDPlayEntityUpdatePos:
						// A periodic position refresh can occur later while frozen.
						if len(packets[i]) < 4 {
							packets[i] = append(packets[i], fmt.Sprintf("pos %x", tail))
						}
					case server.IDPlayRemoveEntity:
						if len(tail) > 0 {
							t.Fatalf("trailing removal bytes %x", p.Data)
						}
						packets[i] = append(packets[i], "removed")
					}
				}
			}
			checkPackets := func(edited bool) {
				t.Helper()
				deadline := time.Now().Add(6 * time.Second)
				for {
					if c.now() != c.age {
						t.Fatal("unexpected time change")
					}
					complete := true
					for i, n := range before {
						first := fmt.Sprintf("data 0508010807%02x010000ff", n)
						want := []string{"spawn", first, "pos 00000000000000", first}
						if edited {
							// Each valid load republishes the stack even for a change to
							// Health, Age or PickupDelay only. Invalid stacks retire immediately.
							next := fmt.Sprintf("data 0807%02x010000ff", after[i])
							switch {
							case after[i] == 0:
								next = "removed"
							case i == 3 || i == 14:
								next = fmt.Sprintf("data 0807%02xa8070000ff", after[i])
							case i == 5:
								next = "data 080701bf0701000303ff"
							}
							want = append(want, next)
						}
						got := packets[i]
						if !slices.Equal(got, want) {
							if len(got) < len(want) && slices.Equal(got, want[:len(got)]) && time.Now().Before(deadline) {
								complete = false
								continue
							}
							t.Fatalf("case %d edited %v got %v want %v", i, edited, got, want)
						}
					}
					if complete {
						return
					}
				}
			}
			checkState := func(edited bool, steps int) {
				t.Helper()
				for i, n := range before {
					if edited {
						n = after[i]
					}
					if n == 0 {
						c.command("execute if entity "+sel(i), "commands.execute.conditional.fail")
						continue
					}
					a := c.command("data get entity "+sel(i), "commands.data.entity.query")
					if len(a) != 2 {
						t.Fatalf("missing item %d", i)
					}
					r := snbtReader{s: mobKBComponentTextBB(a[1])}
					m, _ := r.value().(map[string]any)
					age, delay := steps, 32767
					want := map[string]any{"id": "minecraft:stone", "count": float64(n)}
					if edited {
						age++
						switch i {
						case 0:
							age = 81 + steps
						case 3, 14:
							want["id"] = "minecraft:gold_ingot"
						case 5:
							want["id"] = "minecraft:iron_sword"
							want["components"] = map[string]any{"minecraft:damage": float64(3)}
						case 7:
							delay = 5 - steps
						}
					}
					if r.truncated || !reflect.DeepEqual(m["Item"], want) || m["Age"] != float64(age) || m["PickupDelay"] != float64(delay) {
						t.Fatalf("case %d after edit %v got %v age %v delay %v want %v age %d delay %d", i, edited, m["Item"], m["Age"], m["PickupDelay"], want, age, delay)
					}
				}
			}
			for i, val := range inputs {
				x, z := position(i)
				c.command(fmt.Sprintf(`summon item %.1f -50 %.1f {Tags:["dy%d"],NoGravity:1b,PickupDelay:32767s,Item:{id:"minecraft:stone",count:%s}}`, x, z, i, val), "commands.summon.success")
			}
			checkState(false, 0)
			checkPackets(false)
			c.advance(1)
			checkState(false, 1)
			checkPackets(false)
			edits := []string{
				"merge %s {Age:81s}",
				"modify %s Item.count set value 4",
				"modify %s Item.count set value 100",
				"modify %s Item.id set value \"minecraft:gold_ingot\"",
				"remove %s Item.count",
				"modify %s Item set value {id:\"minecraft:iron_sword\",count:1,components:{\"minecraft:damage\":3}}",
				"merge %s {Item:{id:\"minecraft:stone\",count:7}}",
				"merge %s {PickupDelay:5s}",
				"modify %s Item set value {}", "remove %s Item", "modify %s Item.id set value \"minecraft:air\"", "modify %s Item set value 1b",
				"modify %s Item set value {id:\"minecraft:not_there\"}", "remove %s Item.id",
				"modify %s Item set value {id:\"gold_ingot\",count:15}", "merge %s {Health:4s}",
			}
			for i, edit := range edits {
				c.command("data "+fmt.Sprintf(edit, "entity "+sel(i)), "")
			}

			checkState(true, 0)
			checkPackets(true)
			c.advance(2)
			checkState(true, 2)
			checkPackets(true)
		})
	}
}
