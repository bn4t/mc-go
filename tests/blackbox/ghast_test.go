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

// Capture all three shots and a separate player-reflected fireball. The
// expected suffixes are X/Y/Z, LpVec3 and all three angles. IDs vary
// across worlds, so check the owner against the paired shooter.
func TestGhastShootParity(t *testing.T) {
	compareGhastShots(t, [3]int{0, -60, 14}, "3fe0000000000004c04cc000000000004025000000000000f9ff735afbf1008000")
}

func TestGhastDiagonalParity(t *testing.T) {
	compareGhastShots(t, [3]int{5, -57, 13}, "40104188d0000000c04b400000000000402388866800000049ef7528f539007100")
}

func compareGhastShots(t *testing.T, block [3]int, expected string) {
	t.Helper()
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("P")}, func(s *server.Server) { s.ViewDistance = 3 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "P")
			c := &combatClock{t: t, peer: peer}
			c.freeze()
			c.command("gamemode creative @s", "")
			c.command("gamerule minecraft:mob_griefing false", "commands.gamerule.set")
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("gamerule minecraft:natural_health_regeneration false", "commands.gamerule.set")
			c.command("kill @e[type=!player]", "")
			place := func(x, z float64) {
				c.command(fmt.Sprintf("tp @s %g -60 %g 0 0", x, z), "commands.teleport.success.location.single")
				if err := peer.Move(x, -60, z, 0, 0, true); err != nil {
					t.Fatal(err)
				}
				if c.now() != c.age {
					t.Fatal("world advanced during teleport")
				}
			}
			place(.5, .5)
			c.command("fill -8 -60 2 8 -60 2 stone", "commands.fill.success")
			c.command("fill -8 -59 2 8 -59 2 stone_slab", "commands.fill.success")
			c.command("effect give @s minecraft:resistance 300 4 true", "commands.effect.give.success.single")
			ghastType, _ := server.EntityTypeID("ghast")
			ballType, _ := server.EntityTypeID("fireball")
			var ghast, ball int32
			var warns, fires, ons, offs, shots []int64
			launched := map[int32]bool{}
			var dead, reflect bool
			c.observe = func(pkt conformance.Packet) {
				f := fwPkt{id: pkt.ID, data: pkt.Data}
				switch pkt.ID {
				case server.IDPlaySpawnEntity:
					s, ok := fwDecodeSpawn(f)
					if !ok {
						t.Fatal("malformed spawn")
					}
					if s.typ == ghastType {
						if s.eid <= 0 || ghast != 0 {
							t.Fatalf("unexpected ghast %d, tracked %d", s.eid, ghast)
						}
						ghast = s.eid
					}
					if s.typ == ballType {
						if reflect {
							if ball != 0 || s.data != 0 {
								t.Fatalf("expected a single ownerless fireball, got %+v", s)
							}
							ball = s.eid
							return
						}
						if s.eid <= 0 || launched[s.eid] || ghast <= 0 || s.data != ghast {
							t.Fatalf("invalid shot %d owner %d, ghast %d", s.eid, s.data, ghast)
						}
						launched[s.eid] = true
						r := protocol.NewPacketReader(pkt.Data)
						r.VarInt()
						r.UUID()
						r.VarInt()
						segment, err := r.Read(33)
						owner, end := r.VarInt()
						if err != nil || end != nil || owner != ghast || r.Remaining() != 0 || fmt.Sprintf("%x", segment) != expected {
							t.Fatalf("shot %d origin, velocity and angles %x, want %s. owner %d, ghast %d", s.eid, segment, expected, owner, ghast)
						}
						shots = append(shots, c.age)
					}
				case server.IDPlayEntityMetadata:
					id, entries := fwDecodeMeta(pkt.Data)
					if id != ghast || reflect {
						return
					}
					for _, e := range entries {
						if e.idx == 16 && e.typ == 8 {
							if e.b {
								ons = append(ons, c.age)
							} else {
								if len(shots) != len(offs)+1 {
									t.Fatal("charge cleared before launch")
								}
								offs = append(offs, c.age)
							}
						}
					}
				case server.IDPlayLevelEvent:
					if ev, x, y, z, ok := fwLevelEvent(f); ok && (ev == 1015 || ev == 1016) {
						if [3]int{x, y, z} != block || len(pkt.Data) != 17 || string(pkt.Data[12:]) != "\x00\x00\x00\x00\x00" {
							t.Fatalf("event %d body %x at %d %d %d, want local event at %v with zero data", ev, pkt.Data, x, y, z, block)
						}
						if ev == 1015 {
							warns = append(warns, c.age)
						}
						if ev == 1016 {
							fires = append(fires, c.age)
						}
					}
				case server.IDPlayEntityEvent:
					r := protocol.NewPacketReader(pkt.Data)
					id, err := r.Int()
					event, err2 := r.Byte()
					if err != nil || err2 != nil || r.Remaining() != 0 {
						t.Fatal("malformed event")
					}
					if reflect && id == ghast && event == 3 {
						dead = true
					}
				}
			}
			// Keep the shooter within vertical range without disabling its AI.
			source := fmt.Sprintf("%.1f %d %.1f", float64(block[0])+.5, block[1], float64(block[2])+.5)
			c.command("summon ghast "+source+` {attributes:[{id:"minecraft:flying_speed",base:0.0d}],PersistenceRequired:1b}`, "commands.summon.success")
			c.now()
			if ghast <= 0 {
				t.Fatal("no shooter")
			}
			c.command("gamemode survival @s", "commands.gamemode.success.self")
			start := c.age
			// The first acquisition is random. Keep the capture live through
			// the cooldown, then use single steps around the next warning.
			for c.age-start < 300 && len(fires) < 3 {
				if len(fires) > 0 && c.age == fires[len(fires)-1]+2 {
					c.advance(44)
				} else {
					c.advance(1)
				}
				// While game time is frozen the tracker continues to run. Drain
				// that frame before stepping past a transition, even if the first
				// time query arrived before the metadata packet.
				deadline := time.Now().Add(5 * time.Second)
				for (len(warns) > len(ons) && c.age == warns[len(warns)-1]+1) || len(fires) > len(offs) {
					if c.now() != c.age || time.Now().After(deadline) {
						t.Fatalf("charge transition missing at %d, warning %v on %v shot %v off %v", c.age, warns, ons, fires, offs)
					}
				}
			}
			c.advance(2)
			t.Logf("start=%d warning=%v charging=%v fire=%v clear=%v shots=%v", start, warns, ons, fires, offs, shots)
			if len(warns) != 3 || len(ons) != 3 || len(fires) != 3 || len(offs) != 3 || !slices.Equal(fires, shots) {
				t.Fatal("expected three complete firing cycles")
			}
			for i, fire := range fires {
				if fire-warns[i] != 10 || i > 0 && fire-fires[i-1] != 60 {
					t.Fatalf("cycle %d warning or cooldown mismatch", i)
				}
				if d := ons[i] - warns[i]; d != 1 {
					t.Fatalf("cycle %d charging after %d ticks", i, d)
				}
				if d := offs[i] - fire; d != 0 {
					t.Fatalf("cycle %d cleared after %d ticks", i, d)
				}
			}
			c.command("gamemode creative @s", "commands.gamemode.success.self")
			c.command("kill @e[type=!player]", "")
			c.advance(21)
			reflect = true
			ghast = 0
			place(8.5, 4.5)
			c.command("summon ghast 8.5 -60 12.5 {NoAI:1b}", "commands.summon.success")
			c.command("summon fireball 8.5 -58.9 6.5 {Motion:[0.0d,0.0d,0.0d]}", "commands.summon.success")
			c.now()
			if ghast <= 0 || ball <= 0 {
				t.Fatalf("missing reflected pair %d %d", ghast, ball)
			}
			var b protocol.Buffer
			b.VarInt(ball)
			if err := peer.SendPacket(server.IDPlayAttackSB, b.Bytes()); err != nil {
				t.Fatal(err)
			}
			c.advance(18)
			if !dead {
				t.Fatal("reflected fireball failed to kill its target")
			}
		})
	}
}
