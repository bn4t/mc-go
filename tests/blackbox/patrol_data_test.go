package blackbox

import (
	"fmt"
	"mc-go/internal/server"
	"slices"
	"testing"
)

func TestPatrolDataParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "5", "simulation-distance": "5", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Cap2")}, func(s *server.Server) {
		s.ViewDistance = 5
		s.SimulationDistance = 5
		s.GameMode = server.GameModeCreative
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "Cap2")
			c := &combatClock{t: t, peer: peer}
			c.freeze()
			c.command("time set 6000", "commands.time.set.absolute")
			c.command("gamerule minecraft:spawn_patrols false", "commands.gamerule.set")
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("tp @s 0.5 -60 0.5", "commands.teleport.success.location.single")
			tests := []struct {
				species, body  string
				leader, active float64
				goal           []int32
			}{
				{"pillager", `PatrolLeader:1b,Patrolling:1b,patrol_target:[I;17,-60,7]`, 1, 1, []int32{17, -60, 7}},
				{"pillager", `PatrolLeader:-1b,Patrolling:-1b,patrol_target:[I;-17,-60,7]`, 1, 1, []int32{-17, -60, 7}},
				{"pillager", `PatrolLeader:256,Patrolling:257,patrol_target:[1,2,3]`, 0, 1, []int32{1, 2, 3}},
				{"pillager", `PatrolLeader:0.1d,Patrolling:-0.1d,patrol_target:[1.9d,-2.7d,3.6d]`, 0, 1, []int32{1, -2, 3}},
				{"pillager", `PatrolLeader:"yes",Patrolling:"true",patrol_target:[B;-3b,0b,3b]`, 0, 0, []int32{-3, 0, 3}},
				{"pillager", `patrol_target:[I;1,2,3,4]`, 0, 0, []int32{1, 2, 3}},
				{"pillager", `patrol_target:[I;1,2]`, 0, 0, nil},
				{"pillager", `patrol_target:[L;1L,2L,3000000000L]`, 0, 0, []int32{1, 2, -1294967296}},
				{"pillager", `patrol_target:["1","2","3"]`, 0, 0, nil},
				{"vindicator", `Patrolling:1b,patrol_target:[I;30000001,256,-30000001]`, 0, 1, []int32{30000001, 256, -30000001}},
				{"evoker", `Patrolling:0b,patrol_target:[I;1000,-4096,-1000]`, 0, 0, []int32{1000, -4096, -1000}},
				{"illusioner", `PatrolLeader:1b,patrol_target:[I;21,1,2]`, 1, 0, []int32{21, 1, 2}},
				{"witch", `Patrolling:1b,PatrolLeader:1b,patrol_target:[I;9,-60,9]`, 1, 1, []int32{9, -60, 9}},
				{"ravager", `Patrolling:1b,patrol_target:[I;9,-60,9]`, 0, 1, []int32{9, -60, 9}},
				{"zombie", `PatrolLeader:1b,Patrolling:1b,patrol_target:[I;9,-60,9]`, 0, 0, nil},
				{"pillager", `PatrolLeader:1b,Patrolling:1b`, 1, 1, nil},
				{"pillager", `Patrolling:0b,patrol_target:[I;2147483647,-2147483648,0]`, 0, 0, []int32{2147483647, -2147483648, 0}},
			}
			for i, h := range tests {
				c.command(fmt.Sprintf("summon %s %d -50 %d {Tags:[\"patrol%d\"],NoAI:1b,NoGravity:1b,%s}", h.species, -16+i%5*8, 5+i/5*7, i, h.body), "commands.summon.success")
				sel := fmt.Sprintf("@e[tag=patrol%d,limit=1]", i)
				check := func(phase string, leader, active float64, goal []int32) {
					t.Helper()
					args := c.command("data get entity "+sel, "commands.data.entity.query")
					if len(args) != 2 {
						t.Fatal("missing result")
					}
					r := snbtReader{s: mobKBComponentTextBB(args[1])}
					m, _ := r.value().(map[string]any)
					if m == nil || r.truncated {
						t.Fatal("bad data")
					}
					l, a, g := m["PatrolLeader"], m["Patrolling"], m["patrol_target"]
					if h.species == "zombie" {
						if l != nil || a != nil || g != nil {
							t.Fatalf("zombie %s has patrol data %v %v %v", phase, l, a, g)
						}
						return
					}
					if l != leader || a != active {
						t.Fatalf("%d %s flags %v %v, want %v %v", i, phase, l, a, leader, active)
					}
					if goal == nil {
						if g != nil {
							t.Fatalf("%d %s unexpected target %v", i, phase, g)
						}
						return
					}
					want := []any{"I;", float64(goal[0]), float64(goal[1]), float64(goal[2])}
					arr, _ := g.([]any)
					if !slices.Equal(arr, want) {
						t.Fatalf("%d %s target %v want %v", i, phase, g, want)
					}
				}
				check("initial", h.leader, h.active, h.goal)
				c.command("data merge entity "+sel+" {PatrolLeader:0b,Patrolling:1b,patrol_target:[I;-8,6,-3]}", "commands.data.entity.modified")
				check("replaced", 0, 1, []int32{-8, 6, -3})
				if h.species != "zombie" {
					c.command("data remove entity "+sel+" patrol_target", "commands.data.entity.modified")
					check("cleared", 0, 1, nil)
				}
			}
		})
	}
}
