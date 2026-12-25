package blackbox

import (
	"fmt"
	"maps"
	"math"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A size-four parent leaves size-two children. Each leaves two to four
// small slimes. The last wave dies without splitting.
func TestSlimeSplitParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("BOATA", "BOATB", "BOATC")}, func(s *server.Server) { s.GameMode = server.GameModeSurvival; s.ViewDistance = 3 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "BOATA")
			b := openChatTestPeer(t, host.addr, "BOATB")
			spectator := openChatTestPeer(t, host.addr, "BOATC")
			c := &combatClock{t: t, peer: peer}
			c.freeze()
			c.command("gamemode spectator BOATC", "commands.gamemode.success.other")
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("kill @e[type=minecraft:slime]", "")
			c.command("tp @s 8.5 -60 0.5 0 0", "commands.teleport.success.location.single")
			c.command("tp BOATB 9.5 -60 14.5", "commands.teleport.success.location.single")
			capturePlayCommand(t, b, "time query gametime")
			capturePlayCommand(t, spectator, "time query gametime")
			c.advance(21)
			ty, _ := server.EntityTypeID("slime")
			parents, children := map[int32]bool{}, map[int32]bool{}
			removed := map[int32]bool{}
			// At death tick 20 each separate event 60 opens one group. Its
			// child spawns precede the removal of that parent.
			var splitting int32
			var siblings int
			wave := 0
			var trace []string
			grid := map[[2]bool]bool{}
			c.observe = func(f conformance.Packet) {
				r := protocol.NewPacketReader(f.Data)
				switch f.ID {
				case server.IDPlaySpawnEntity:
					mob, ok := fwDecodeSpawn(fwPkt{id: f.ID, data: f.Data})
					if !ok {
						t.Fatal("malformed spawn")
					}
					if mob.typ != ty {
						return
					}
					if mob.eid <= 0 || parents[mob.eid] || children[mob.eid] {
						t.Fatalf("unexpected slime ID %d", mob.eid)
					}
					if wave > 0 {
						if splitting == 0 || wave == 3 {
							t.Fatalf("unexpected child %d in wave %d after %v", mob.eid, wave, trace)
						}
						siblings++
					}
					children[mob.eid] = true
					trace = append(trace, fmt.Sprintf("+%d", mob.eid))
					if wave == 1 && (math.Abs(math.Abs(mob.x-9.5)-.52) > .00001 || math.Abs(math.Abs(mob.z-9.5)-.52) > .00001 || math.Abs(mob.y+59.5) > .00001) {
						t.Fatalf("first child at %g %g %g", mob.x, mob.y, mob.z)
					}
					if wave == 1 {
						cell := [2]bool{mob.x > 9.5, mob.z > 9.5}
						if grid[cell] {
							t.Fatalf("two children in cell %v", cell)
						}
						grid[cell] = true
					}
				case server.IDPlayEntityEvent:
					id, a := r.Int()
					event, b := r.Byte()
					if a != nil || b != nil {
						t.Fatal("malformed entity event")
					}
					if parents[id] && event == 60 {
						if splitting != 0 || removed[id] {
							t.Fatalf("unexpected death event for %d after %v", id, trace)
						}
						splitting = id
						siblings = 0
						trace = append(trace, fmt.Sprintf("p%d", id))
					}
				case server.IDPlayRemoveEntity:
					n, err := r.VarInt()
					if err != nil || n < 0 {
						t.Fatal("malformed removals")
					}
					for range n {
						id, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if parents[id] {
							if splitting != id || removed[id] || wave < 3 && (siblings < 2 || siblings > 4) || wave == 3 && siblings != 0 {
								t.Fatalf("wave %d parent %d, %d children before removal, trace %v", wave, id, siblings, trace)
							}
							removed[id] = true
							splitting = 0
							trace = append(trace, fmt.Sprintf("-%d", id))
						}
					}
				}
			}
			// Establish that the original observing connection has the same parent
			// as the summoner before allowing it to die.
			observe := c.observe
			c.command("summon slime 9.5 -60 9.5 {Size:3,NoAI:1b}", "commands.summon.success")
			c.now()
			if len(children) != 1 {
				t.Fatalf("missing parent: %v", trace)
			}
			original := children
			children = map[int32]bool{}
			c = &combatClock{t: t, peer: b, age: c.age, observe: observe}
			if c.now() != c.age || !maps.Equal(original, children) {
				t.Fatalf("summoner saw %v, observer saw %v", original, children)
			}
			for wave = 1; wave <= 3; wave++ {
				parents, children = children, map[int32]bool{}
				clear(removed)
				trace = nil
				key := "commands.kill.success.multiple"
				if wave == 1 {
					key = "commands.kill.success.single"
				}
				c.command("kill @e[type=slime]", key)
				c.advance(19)
				if len(trace) != 0 {
					t.Fatalf("wave %d advanced before death tick 20: %v", wave, trace)
				}
				c.advance(1)
				t.Logf("wave %d death tick 20 %v", wave, trace)
				if splitting != 0 || len(removed) != len(parents) {
					t.Fatalf("removed %v want %v", removed, parents)
				}
				n := len(trace)
				c.advance(1)
				if len(trace) != n {
					t.Fatalf("late actions in wave %d: %v", wave, trace[n:])
				}
			}
		})
	}
}
