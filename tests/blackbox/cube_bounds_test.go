package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/internal/server"
)

// Compare the positive X, Y and Z faces at single-precision dimension
// boundaries. The eye height uses an independent local-coordinate
// teleport. All actors remain frozen in open air.
func TestCubeBoundsParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("P")}, func(s *server.Server) { s.ViewDistance = 4; s.GameMode = server.GameModeCreative })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "P")
			c := &combatClock{t: t, peer: peer}
			c.freeze()
			c.command("tp @s 0.5 -58 0.5", "commands.teleport.success.location.single")
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("difficulty normal", "")
			c.command(`summon armor_stand 0 -55 0 {Tags:["height"],Marker:1b,NoGravity:1b}`, "commands.summon.success")
			count := func(cmd string) int {
				t.Helper()
				for _, f := range capturePlayCommand(t, peer, cmd) {
					if f.ID != server.IDPlaySystemChatCB {
						continue
					}
					key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", f.ID, f.Data))
					if !ok {
						continue
					}
					if key == "commands.execute.conditional.fail" {
						return 0
					}
					if key == "commands.execute.conditional.pass_count" && len(args) == 1 && args[0] == int32(1) {
						return 1
					}
				}
				t.Fatalf("no single or empty selection for %s", cmd)
				return -1
			}
			cases := []struct {
				name       string
				size       int
				age        int
				side, eyes float32
			}{
				{"slime", 1, 0, .52, .325}, {"slime", 3, 0, .52, .325}, {"slime", 4, 0, .52, .325},
				{"magma_cube", 1, 0, .52, .325}, {"magma_cube", 2, 0, .52, .325}, {"magma_cube", 5, 0, .52, .325},
				{"sulfur_cube", 1, 0, .49, .175}, {"sulfur_cube", 2, 0, .49, .175}, {"sulfur_cube", 4, -100, .49, .175}, {"sulfur_cube", 1, -200, .49, .175},
			}
			for i, tc := range cases {
				x, z := float64(-16+i%5*8), float64(5+i/5*8)
				tag := fmt.Sprintf("bounds%d", i)
				c.command(fmt.Sprintf("summon %s %.1f -50 %.1f {Tags:[\"%s\"],NoAI:1b,NoGravity:1b,PersistenceRequired:1b,Size:%d,Age:%d}", tc.name, x, z, tag, tc.size-1, tc.age), "commands.summon.success")
				side := float64(tc.side * float32(tc.size))
				var got []int
				for _, edge := range [][3]float64{{x + side/2, -50, z}, {x, -50 + side, z}, {x, -50, z + side/2}} {
					for _, delta := range []float64{-1e-9, 1e-9} {
						q := edge
						for j, origin := range []float64{x, -50, z} {
							if q[j] != origin {
								q[j] += delta
							}
						}
						cmd := fmt.Sprintf("execute if entity @e[tag=%s,x=%.12f,y=%.12f,z=%.12f,dx=0,dy=0,dz=0]", tag, q[0], q[1], q[2])
						got = append(got, count(cmd))
					}
				}
				c.command("execute as @e[tag="+tag+",limit=1] positioned 10.5 -50 20.5 anchored eyes run tp @e[tag=height,limit=1] ^ ^ ^", "commands.teleport.success.location.single")
				args := c.command("data get entity @e[tag=height,limit=1] Pos", "commands.data.entity.query")
				if len(args) != 2 {
					t.Fatalf("cube %d: missing anchor position %v", i, args)
				}
				r := snbtReader{s: mobKBComponentTextBB(args[1])}
				pos, _ := r.value().([]any)
				eye := -50 + float64(tc.eyes*float32(tc.size))
				t.Logf("%d %s size %d age %d side %.12f edges %v eye %v want %.14f", i, tc.name, tc.size, tc.age, side, got, pos, eye)
				if !slices.Equal(got, []int{1, 0, 1, 0, 1, 0}) || r.truncated || len(pos) != 3 || pos[0] != 10.5 || pos[1] != eye || pos[2] != 20.5 {
					t.Errorf("cube %d: faces %v or anchored position %v", i, got, pos)
				}
			}
			if c.now() != c.age {
				t.Fatal("world advanced")
			}
		})
	}
}
