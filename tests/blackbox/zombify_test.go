package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/server"
)

// TestOverworldZombifyParity follows the same five subjects from spawn
// through the last unconverted tick, replacement and both blocking cases.
func TestOverworldZombifyParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{
		"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0",
	}, map[string]string{"ops.json": opsJSONFor("Keeper")}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
		s.ViewDistance = 4
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			p := openChatTestPeer(t, host.addr, "Keeper")
			c := &combatClock{t: t, peer: p}
			c.freezeAt(4, .5, -57, 10.5, map[[2]int32]bool{{-1, 0}: true, {0, 0}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("difficulty normal", "")
			c.waitForEntityTicks([2]int32{-1, 0}, [2]int32{0, 0})
			// Separate pens prevent combat or wandering during the long steps.
			rows := []struct{ kind, replacement, extra string }{
				{"piglin", "zombified_piglin", ""},
				{"piglin_brute", "zombified_piglin", ""},
				{"hoglin", "zoglin", ""},
				{"piglin", "", "IsImmuneToZombification:1b,"},
				{"piglin", "", "NoAI:1b,"},
			}
			for i, r := range rows {
				x := -12 + 6*i
				c.command(fmt.Sprintf("fill %d -61 2 %d -56 6 stone hollow", x-2, x+2), "commands.fill.success")
				c.command(fmt.Sprintf("summon %s %.1f -60 4.5 {%sTags:[\"age%d\"],PersistenceRequired:1b}", r.kind, float64(x)+.5, r.extra, i), "commands.summon.success")
			}
			wantHealth := map[string]float64{"piglin": 16, "piglin_brute": 50, "hoglin": 40, "zombified_piglin": 20, "zoglin": 40}
			var elapsed int64
			for _, tick := range []int64{0, 200, 300, 301, 310, 360} {
				if tick > 0 {
					c.advance(tick - elapsed)
				}
				elapsed = tick
				for i, r := range rows {
					kind, want := r.kind, tick
					if r.replacement == "" {
						want = 0
					} else if tick > 300 {
						kind = r.replacement
						c.command(fmt.Sprintf("execute if entity @e[type=%s,tag=age%d]", r.kind, i), "commands.execute.conditional.fail")
					}
					sel := fmt.Sprintf("@e[type=%s,tag=age%d,limit=1]", kind, i)
					a := c.command("data get entity "+sel, "commands.data.entity.query")
					if len(a) != 2 {
						t.Fatalf("tick %d, missing data for %s", tick, sel)
					}
					reader := snbtReader{s: mobKBComponentTextBB(a[1])}
					m, _ := reader.value().(map[string]any)
					if reader.truncated || m == nil {
						t.Fatalf("tick %d, incomplete data for %s", tick, sel)
					}
					if m["Health"] != wantHealth[kind] {
						t.Fatalf("tick %d %s health %v, want %g", tick, sel, m["Health"], wantHealth[kind])
					}
					counter := m["TimeInOverworld"]
					if kind == r.kind {
						if counter != float64(want) {
							t.Fatalf("tick %d, %s counter %v, want %d", tick, sel, counter, want)
						}
					} else {
						if counter != nil {
							t.Fatalf("tick %d, %s retained counter %v", tick, sel, counter)
						}
						active, _ := m["active_effects"].([]any)
						if len(active) != 1 {
							t.Fatalf("tick %d, %s effects %v", tick, sel, active)
						}
						effect, _ := active[0].(map[string]any)
						if effect["id"] != "minecraft:nausea" || effect["duration"] != float64(501-tick) {
							t.Fatalf("tick %d, %s effect %v", tick, sel, effect)
						}
					}
				}
				t.Logf("confirmed types and counters at step %d", tick)
			}
		})
	}
}
