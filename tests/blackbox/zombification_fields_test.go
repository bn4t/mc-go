package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/server"
)

func TestZombificationFieldsParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Pickup")}, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 4 })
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

			// Expected byte and signed counter at spawn, after one step,
			// after an edit, and one step after that edit. Converted types
			// have neither field.
			rows := []struct {
				kind, fields string
				noAI         int
				want         [][2]int
			}{
				{"piglin", "IsImmuneToZombification:1b,TimeInOverworld:198", 0, [][2]int{{1, 198}, {1, 0}, {0, 0}, {0, 1}}},
				{"piglin_brute", "IsImmuneToZombification:0b,TimeInOverworld:203", 1, [][2]int{{0, 203}, {0, 203}, {0, 0}, {0, 0}}},
				{"hoglin", "IsImmuneToZombification:0b,TimeInOverworld:298", 0, [][2]int{{0, 298}, {0, 299}, {1, 45}, {1, 0}}},
				{"piglin", "IsImmuneToZombification:-1b,TimeInOverworld:-4", 1, [][2]int{{1, -4}, {1, -4}, {0, -7}, {0, -7}}},
				{"piglin_brute", "IsImmuneToZombification:2,TimeInOverworld:44.9f", 1, [][2]int{{1, 44}, {1, 44}, {0, 44}, {0, 44}}},
				{"hoglin", "IsImmuneToZombification:1s,TimeInOverworld:-3.5d", 1, [][2]int{{1, -4}, {1, -4}, {1, 0}, {1, 0}}},
				{"piglin_brute", "IsImmuneToZombification:0.9d,TimeInOverworld:12b", 1, [][2]int{{0, 12}, {0, 12}, {1, 45}, {1, 45}}},
				{"piglin", "IsImmuneToZombification:257,TimeInOverworld:\"52\"", 1, [][2]int{{1, 0}, {1, 0}, {0, -7}, {0, -7}}},
				{"hoglin", "IsImmuneToZombification:2.6f,TimeInOverworld:101L", 1, [][2]int{{1, 101}, {1, 101}, {0, 101}, {0, 101}}},
				{"piglin", "IsImmuneToZombification:0b,TimeInOverworld:203", 0, [][2]int{{0, 203}, {0, 204}, {0, 0}, {0, 1}}},
				{"piglin_brute", "IsImmuneToZombification:1b,TimeInOverworld:257", 1, [][2]int{{1, 257}, {1, 257}, {1, 45}, {1, 45}}},
				{"piglin_brute", "IsImmuneToZombification:1b,TimeInOverworld:23", 0, [][2]int{{1, 23}, {1, 0}, {0, -7}, {0, -6}}},
				{"hoglin", "IsImmuneToZombification:1b,TimeInOverworld:257", 1, [][2]int{{1, 257}, {1, 257}, {0, 257}, {0, 257}}},
				{"hoglin", "IsImmuneToZombification:1b,TimeInOverworld:23", 0, [][2]int{{1, 23}, {1, 0}, {1, 0}, {1, 0}}},
				{"zombified_piglin", "IsImmuneToZombification:1b,TimeInOverworld:23", 1, nil},
				{"zoglin", "IsImmuneToZombification:1b,TimeInOverworld:23", 1, nil},
			}
			s := func(i int) string { return fmt.Sprintf("@e[tag=tz%d,limit=1]", i) }
			check := func(j int) {
				t.Helper()
				for i := range rows {
					a := c.command("data get entity "+s(i), "commands.data.entity.query")
					if len(a) != 2 {
						t.Fatalf("missing data reply for %s", s(i))
					}
					r := snbtReader{s: mobKBComponentTextBB(a[1])}
					m, _ := r.value().(map[string]any)
					if r.truncated || m == nil {
						t.Fatal("missing conversion state")
					}
					immune, counter := m["IsImmuneToZombification"], m["TimeInOverworld"]
					if rows[i].want == nil {
						if immune != nil || counter != nil {
							t.Fatalf("%s retained inapplicable fields %v/%v", rows[i].kind, immune, counter)
						}
						continue
					}
					w := rows[i].want[j]
					if immune != float64(w[0]) || counter != float64(w[1]) {
						t.Fatalf("case %d %s phase %d got %v/%v, want %v", i, rows[i].kind, j, immune, counter, w)
					}
				}
			}
			for i, v := range rows {
				c.command(fmt.Sprintf("summon %s %.1f -50 %.1f {Tags:[\"tz%d\"],NoAI:%db,NoGravity:1b,PersistenceRequired:1b,%s}", rows[i].kind, float64(-12+i%4*8)+.5, float64(6+i/4*7)+.5, i, v.noAI, v.fields), "commands.summon.success")
			}
			check(0)
			c.advance(1)
			check(1)
			for i := range rows {
				if i%4 == 0 {
					c.command("data remove entity "+s(i)+" IsImmuneToZombification", "")
				} else if i%4 == 1 {
					c.command("data remove entity "+s(i)+" TimeInOverworld", "")
				} else if i%4 == 2 {
					c.command("data merge entity "+s(i)+" {IsImmuneToZombification:1b,TimeInOverworld:45}", "")
				} else {
					c.command("data merge entity "+s(i)+" {IsImmuneToZombification:0b,TimeInOverworld:-7}", "")
				}
			}
			check(2)
			c.advance(1)
			check(3)
		})
	}
}
