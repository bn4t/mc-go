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

// Follow the arrow which actually hits. A missed shot, a periodic
// refresh of an unrelated effect and a late setup packet cannot
// substitute for that arrow's metadata and effect on the victim.
func TestTippedArrowParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{
		"view-distance":                  "3",
		"command-spam-threshold-seconds": "0",
		"difficulty":                     "normal",
	}, map[string]string{"ops.json": opsJSONFor("P")}, func(s *server.Server) { s.ViewDistance = 3 })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "P")
			c := &combatClock{t: t, peer: peer, receiptTimeout: 20 * time.Second}
			c.freezeAt(3, 8.5, 136, 6.5, map[[2]int32]bool{{0, 0}: true})
			c.capture("gamemode creative @s")
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("gamerule minecraft:mob_drops false", "commands.gamerule.set")
			c.command("gamerule minecraft:natural_health_regeneration false", "commands.gamerule.set")
			c.command("time set 18000", "commands.time.set.absolute")
			c.command("difficulty hard", "commands.difficulty.success")
			c.command("fill 0 135 0 15 135 15 stone", "commands.fill.success")
			c.capture("kill @e[type=!player]")
			c.waitForEntityTicks([2]int32{0, 0})
			c.command("tick rate 40", "commands.tick.rate.success")
			c.extra = append(c.extra, server.IDPlayDamageEvent, server.IDPlayUpdateMobEffect)
			for _, row := range []struct{ kind, color, effect string }{
				{"stray", "0b01e0dfaefc0fff", "0100d8040e"},
				{"bogged", "0b01e3c69efc0fff", "1200640e"},
				{"skeleton", "", ""},
			} {
				c.capture("effect clear @s")
				c.command("tp @s 8.5 136 6.5 0 0", "commands.teleport.success.location.single")
				if err := peer.Move(8.5, 136, 6.5, 0, 0, true); err != nil {
					t.Fatal(err)
				}
				c.capture("effect give @s instant_health 1 4")
				c.command("gamemode survival @s", "commands.gamemode.success.self")
				c.advance(20)
				// The first update after pairing may repeat non-default
				// fields. Retain both packets, including their terminators.
				var shooter, hit int32
				shots := map[int32][]string{}
				c.observe = func(p conformance.Packet) {
					r := protocol.NewPacketReader(p.Data)
					switch p.ID {
					case server.IDPlaySpawnEntity:
						sp, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
						if !ok || sp.eid <= 0 {
							t.Fatal(row.kind, "bad spawn", p.Data)
						}
						switch sp.typ {
						case mustEType(t, row.kind):
							if shooter != 0 {
								t.Fatal(row.kind, "extra shooter", sp)
							}
							shooter = sp.eid
						case mustEType(t, "arrow"):
							if _, seen := shots[sp.eid]; seen || shooter == 0 || sp.data != shooter || sp.x != 8.5 || sp.y != 137.64000000804663 || sp.z != 11.5 {
								t.Fatal(row.kind, "launch", sp, "shooter", shooter)
							}
							shots[sp.eid] = []string{"launch"}
						}
					case server.IDPlayEntityMetadata:
						id, err := r.VarInt()
						if err != nil {
							t.Fatal(row.kind, "metadata", err)
						}
						if _, seen := shots[id]; seen {
							b, _ := r.Read(r.Remaining())
							shots[id] = append(shots[id], fmt.Sprintf("color %x", b))
						}
					case server.IDPlayDamageEvent:
						id, a := r.VarInt()
						kind, b := r.VarInt()
						cause, d := r.VarInt()
						direct, e := r.VarInt()
						pos, f := r.Bool()
						if a != nil || b != nil || d != nil || e != nil || f != nil {
							t.Fatal(row.kind, "damage", p.Data)
						}
						if id != peer.EntityID || kind != 0 {
							return
						}
						if _, ok := shots[direct-1]; !ok || cause != shooter+1 || hit != 0 || pos || r.Remaining() != 0 {
							t.Fatalf("%s damage %x shooter %d arrows %v", row.kind, p.Data, shooter, shots)
						}
						hit = direct - 1
						shots[hit] = append(shots[hit], "hit")
					case server.IDPlayUpdateMobEffect:
						id, err := r.VarInt()
						if err != nil || id != peer.EntityID || hit == 0 {
							t.Fatal(row.kind, "unattributed effect", id, hit, p.Data)
						}
						b, _ := r.Read(r.Remaining())
						shots[hit] = append(shots[hit], fmt.Sprintf("effect %x", b))
					case server.IDPlayRemoveEntity:
						n, err := r.VarInt()
						if err != nil || n < 0 {
							t.Fatal(row.kind, "remove", p.Data)
						}
						for range n {
							id, err := r.VarInt()
							if err != nil {
								t.Fatal(row.kind, "remove id", err)
							}
							if _, ok := shots[id]; ok {
								shots[id] = append(shots[id], "remove")
							}
						}
						if r.Remaining() != 0 {
							t.Fatal(row.kind, "remove tail", p.Data)
						}
					}
				}
				c.command("summon "+row.kind+" 8.5 136 11.5 "+`{Tags:[Ranger],Silent:1b,PersistenceRequired:1b,equipment:{mainhand:{id:"minecraft:bow",count:1}},attributes:[{id:"minecraft:movement_speed",base:0.0d}]}`, "commands.summon.success")
				// Acquisition and spread are random. Observe each step window
				// through an actual hit with a bounded opportunity to fire.
				for n := 0; n < 40 && hit == 0; n++ {
					c.advance(6)
					c.now()
				}
				c.advance(2)
				c.now()
				c.observe = nil
				want := []string{"launch", "hit", "remove"}
				if row.effect != "" {
					want = []string{"launch", "color " + row.color, "color " + row.color, "hit", "effect " + row.effect, "remove"}
				}
				if hit <= 0 || !slices.Equal(shots[hit], want) {
					t.Fatalf("%s shooter %d hit %d events %v want %v", row.kind, shooter, hit, shots, want)
				}
				t.Logf("%s shooter %d hit %d %v", row.kind, shooter, hit, shots[hit])
				c.command("gamemode creative @s", "commands.gamemode.success.self")
				c.capture("kill @e[type=!player,distance=..64]")
				c.advance(22)
			}
		})
	}
}
