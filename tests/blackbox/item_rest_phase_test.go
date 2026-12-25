package blackbox

import (
	"fmt"
	"math"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestRestingItemPhaseParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{
		"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0",
	}, map[string]string{"ops.json": opsJSONFor("Tosser")}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
		s.ViewDistance = 4
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "Tosser")
			c := &combatClock{t: t, peer: peer}
			c.freezeAt(4, 12.5, -56, 7.5, map[[2]int32]bool{{0, 0}: true, {1, 0}: true, {2, 0}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")

			// The four simultaneously dropped items have unrelated ages. Each
			// one sits on the same floor before and after an age-only edit.
			c.waitForEntityTicks([2]int32{1, 0})
			c.command("fill 22 -60 8 31 -60 10 stone", "commands.fill.success")
			ids := [4]int32{}
			c.observe = func(p conformance.Packet) {
				if p.ID != server.IDPlaySpawnEntity {
					return
				}
				a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
				typ, _ := server.EntityTypeID("item")
				if ok && a.typ == typ && a.y == -59 && a.z == 9.5 {
					for i := range ids {
						if a.x == float64(23+i*2)+.5 {
							ids[i] = a.eid
						}
					}
				}
			}
			ages := [4]int{0, 30, 83, -32768}
			for i, age := range ages {
				c.command(fmt.Sprintf(`summon item %.1f -59 9.5 {Tags:["rest%d"],Age:%ds,PickupDelay:32767s,Item:{id:"minecraft:stone",count:1}}`, float64(23+i*2)+.5, i, age), "commands.summon.success")
			}
			sel := func(i int) string { return fmt.Sprintf("@e[type=item,tag=rest%d,limit=1]", i) }
			for tick := 1; tick <= 13; tick++ {
				if tick == 8 {
					for i := range ages {
						ages[i] = 201 + i*3
						c.command(fmt.Sprintf("data merge entity %s {Age:%ds}", sel(i), ages[i]), "")
					}
				}
				c.advance(1)
				for i, id := range ids {
					a := c.command("data get entity "+sel(i), "commands.data.entity.query")
					if id <= 0 || len(a) != 2 {
						t.Fatalf("missing item %d at tick %d", i, tick)
					}
					r := snbtReader{s: mobKBComponentTextBB(a[1])}
					m, _ := r.value().(map[string]any)
					pos, _ := m["Pos"].([]any)
					v, _ := m["Motion"].([]any)
					if ages[i] != -32768 {
						ages[i]++
					}
					if r.truncated || len(pos) != 3 || pos[1] != float64(-59) || len(v) != 3 || m["OnGround"] != float64(1) || m["Age"] != float64(ages[i]) {
						t.Fatalf("tick %d item %d ground %v position %v motion %v age %v, want %d", tick, id, m["OnGround"], pos, v, m["Age"], ages[i])
					}
					vy, ok := v[1].(float64)
					phase := min(tick-1, (tick+int(id))%4)
					want := -.04 * float64(phase)
					if !ok || math.Abs(vy-want) > 1e-12 {
						t.Errorf("tick %d item %d age %d vertical speed %v, want %g", tick, id, ages[i], v[1], want)
					}
				}
			}
		})
	}
}
