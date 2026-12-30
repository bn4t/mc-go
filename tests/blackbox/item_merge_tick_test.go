package blackbox

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestItemMergeTickParity(t *testing.T) {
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
			c.freezeAt(4, 8.5, -55, 8.5, map[[2]int32]bool{{0, 0}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.waitForEntityTicks([2]int32{0, 0})

			type input struct {
				count, age, delay int
				dx, dy, vx, vy    float64
			}
			// Each pair occupies its own pocket of air. Times are relative to
			// admission, with different saved ages and pickup delays on purpose.
			a, b := input{count: 2, age: 7, delay: 80}, input{count: 3, age: 17, delay: 100}
			pairs := []struct {
				name          string
				first, second input
				tick, kept    int // zero tick means both survive, kept is relative to the pair
			}{
				{"fresh", input{count: 1, delay: 80}, input{count: 1, delay: 100}, 40, 1},
				{"larger first", input{count: 3, age: 7, delay: 80}, input{count: 2, age: 17, delay: 100}, 40, 0},
				{"equal", input{count: 1, age: 7, delay: 80}, input{count: 1, age: 17, delay: 100}, 40, 1},
				{"over capacity", input{count: 33, age: 7, delay: 80}, input{count: 33, age: 17, delay: 100}, 0, 0},
				{"inside width", a, input{count: 3, age: 17, delay: 100, dx: .749}, 40, 1},
				{"touching width", a, input{count: 3, age: 17, delay: 100, dx: .75}, 0, 0},
				{"inside height", a, input{count: 3, age: 17, delay: 100, dy: .249}, 40, 1},
				{"touching height", a, input{count: 3, age: 17, delay: 100, dy: .25}, 0, 0},
				{"separated", a, input{count: 3, age: 17, delay: 100, dy: .4}, 0, 0},
				{"permanent age", input{count: 2, age: -32768, delay: 80}, b, 0, 0},
				{"permanent delay", input{count: 2, age: 7, delay: 32767}, b, 0, 0},
				{"vertical crossing", input{count: 2, age: 7, delay: 80, dy: 2.05, vy: -.30}, input{count: 3, age: 17, delay: 100, dy: 1.4}, 2, 1},
				{"horizontal crossing", input{count: 2, age: 7, delay: 80, vx: .50}, input{count: 3, age: 17, delay: 100, dx: 1}, 2, 1},
				{"negative age", input{count: 2, age: -1, delay: 80}, b, 40, 1},
				{"no delay", input{count: 2, age: 7}, b, 40, 1},
				{"at capacity", input{count: 32, age: 39, delay: 80}, input{count: 32, age: 39, delay: 100}, 40, 1},
			}
			sel := func(i int) string { return fmt.Sprintf("@e[type=item,tag=merge%d,limit=1]", i) }
			ids := map[int32]int{}
			var removed []int
			updates := map[int][]string{}
			item, _ := server.EntityTypeID("item")
			watching := false
			c.observe = func(p conformance.Packet) {
				if p.ID == server.IDPlaySpawnEntity {
					add, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
					if ok && add.typ == item {
						ids[add.eid] = len(ids)
					}
					return
				}
				if !watching || (p.ID != server.IDPlayRemoveEntity && p.ID != server.IDPlayEntityMetadata) {
					return
				}
				r := protocol.NewPacketReader(p.Data)
				if p.ID == server.IDPlayRemoveEntity {
					n, err := r.VarInt()
					if n != 1 || err != nil || len(updates) != 0 {
						t.Fatalf("removal %x after updates %v", p.Data, updates)
					}
				}
				id, err := r.VarInt()
				i, ok := ids[id]
				if err != nil || !ok {
					t.Fatalf("unpaired item %x", p.Data)
				}
				if p.ID == server.IDPlayRemoveEntity {
					if r.Remaining() != 0 {
						t.Fatalf("long removal %x", p.Data)
					}
					removed = append(removed, i)
				} else {
					updates[i] = append(updates[i], fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]))
				}
			}
			for i, p := range pairs {
				for j, d := range []input{p.first, p.second} {
					x, z := 1.25+4*float64(i%4)+d.dx, 1.5+4*float64(i/4)
					c.command(fmt.Sprintf(`summon item %.4f %.4f %.4f {Tags:["merge%d"],NoGravity:1b,Age:%ds,PickupDelay:%ds,Motion:[%gd,%gd,0d],Item:{id:"minecraft:stone",count:%d}}`, x, -50.5+d.dy, z, 2*i+j, d.age, d.delay, d.vx, d.vy, d.count), "commands.summon.success")
				}
			}
			check := func(tick int) {
				t.Helper()
				for i, p := range pairs {
					for j, d := range []input{p.first, p.second} {
						subject := sel(2*i + j)
						count, age, delay := d.count, d.age, d.delay
						if p.tick > 0 && p.tick <= tick {
							if p.kept != j {
								c.command("execute if entity "+subject, "commands.execute.conditional.fail")
								continue
							}
							count = p.first.count + p.second.count
							age = min(p.first.age, p.second.age)
							delay = max(p.first.delay, p.second.delay)
							// When the first stack wins, the second never decrements
							// its longer delay on the merge tick.
							if p.kept == 0 {
								delay++
							}
						}
						if age != -32768 {
							age += tick
						}
						if delay != 32767 {
							delay = max(0, delay-tick)
						}
						args := c.command("data get entity "+subject, "commands.data.entity.query")
						if len(args) != 2 {
							t.Fatalf("missing %s %d at %d", p.name, j, tick)
						}
						r := snbtReader{s: mobKBComponentTextBB(args[1])}
						m, _ := r.value().(map[string]any)
						it, _ := m["Item"].(map[string]any)
						if r.truncated || it["id"] != "minecraft:stone" || it["count"] != float64(count) || m["Age"] != float64(age) || m["PickupDelay"] != float64(delay) {
							t.Fatalf("step %d %s item %d got %v age %v delay %v want stone x%d age %d delay %d", tick, p.name, j, it, m["Age"], m["PickupDelay"], count, age, delay)
						}
					}
				}
			}
			check(0)
			if len(ids) != 2*len(pairs) {
				t.Fatalf("paired %d items", len(ids))
			}
			// The first tracker pass repeats the summoned metadata.
			awaitPacketTick(t, peer)
			awaitPacketTick(t, peer)
			watching = true
			prev := 0
			for _, tick := range []int{1, 2, 3, 39, 40, 41} {
				c.advance(int64(tick - prev))
				check(tick)
				var want []int
				for i, p := range pairs {
					if p.tick == tick {
						want = append(want, 2*i+1-p.kept)
					}
				}
				deadline := time.Now().Add(5 * time.Second)
				for len(updates) < len(want) && time.Now().Before(deadline) {
					if c.now() != c.age {
						t.Fatal("time drift during stack update")
					}
				}
				if !slices.Equal(removed, want) || len(updates) != len(want) {
					t.Fatalf("step %d removed %v, want %v, updates %v", tick, removed, want, updates)
				}
				for _, lost := range want {
					p := pairs[lost/2]
					payload := fmt.Sprintf("0807%02x010000ff", p.first.count+p.second.count)
					if got := updates[lost^1]; !slices.Equal(got, []string{payload}) {
						t.Fatalf("%s survivor update %v, want %s", p.name, got, payload)
					}
				}
				prev = tick
				removed = nil
				clear(updates)
			}
		})
	}
}
