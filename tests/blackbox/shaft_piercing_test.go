//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Each step lists the newly hurt bodies in packet order. R marks
// the single removal. A spent piercing budget is visible only when
// another body is reached, including on a later step.
func TestShaftPiercingParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		c.extra = append(c.extra, server.IDPlayDamageEvent)
		c.command("tick rate 30", "commands.tick.rate.success")
		field := reboundFieldBB(t, c)
		const shot = "@e[tag=LineShot,limit=1]"
		type vec = [3]float64
		type lane struct {
			level, speed, immune int
			wall                 bool
			hp                   []int
			events               []string
			z, dz                float64
		}
		arrows := []lane{
			{0, 3, 1, false, []int{20, 19}, []string{"1R"}, 0, 0},
			{0, 6, 3, false, []int{20, 20, 19}, []string{"2R"}, 0, 0},
			{0, 6, 7, false, []int{20, 20, 20}, []string{""}, 8.199999988079071, -.005940000057220461},
			{1, 3, 0, false, []int{14}, []string{"0"}, 10.75, 2.9700000286102295},
			{1, 3, 0, false, []int{14, 14}, []string{"01"}, 10.75, 2.9700000286102295},
			{1, 5, 0, false, []int{10, 10, 20}, []string{"01R"}, 0, 0},
			{2, 5, 0, false, []int{10, 10, 10}, []string{"012"}, 12.75, 4.950000047683716},
			{2, 7, 0, false, []int{6, 6, 6, 20}, []string{"012R"}, 0, 0},
			{3, 7, 0, false, []int{6, 6, 6, 6}, []string{"0123"}, 14.75, 6.930000066757202},
			{1, 2, 0, false, []int{16, 16, 20}, []string{"0", "1", "R"}, 0, 0},
			{1, 3, 0, false, []int{14, 14, 20}, []string{"01", "R"}, 0, 0},
			{1, 4, 1, false, []int{20, 19}, []string{"1"}, 11.75, -.3960000038146973},
			{1, 4, 2, false, []int{12, 20}, []string{"0"}, 11.75, -.3960000038146973},
			{1, 4, 3, false, []int{20, 20}, []string{""}, 11.75, .039600000381469734},
			{2, 6, 1, false, []int{20, 18, 18}, []string{"12"}, 13.75, -.594000005722046},
			{1, 4, 0, true, []int{12, 12}, []string{"01"}, 10.949999999254942, 0},
			{1, 7, 0, true, []int{6, 6, 20}, []string{"01"}, 10.949999999254942, 0},
			{127, 8, 0, false, []int{4, 4, 4, 4}, []string{"0123"}, 15.75, 7.920000076293945},
			{-1, 4, 0, false, []int{12, 20}, []string{"0R"}, 0, 0},
		}
		tridents := []lane{
			{0, 3, 1, false, []int{20, 20}, []string{""}, 8.199999988079071, -.029700000286102295},
			{1, 3, 0, false, []int{12, 20}, []string{"0"}, 10.75, -.029700000286102295},
			{1, 4, 1, false, []int{20, 20}, []string{""}, 11.75, -.03960000038146973},
			{2, 5, 0, false, []int{12, 20, 20}, []string{"0"}, 12.75, -.04950000047683716},
			{1, 4, 0, true, []int{12, 20}, []string{"0"}, 11.050000000745058, 0},
			{-1, 4, 0, false, []int{12, 20}, []string{"0"}, 8.199999988079071, -.03960000038146973},
		}
		for _, kind := range []string{"arrow", "spectral_arrow", "trident"} {
			lanes := arrows
			var damageType int32
			if kind == "trident" {
				lanes = tridents
				damageType = 46
			}
			for i, l := range lanes {
				label := fmt.Sprintf("%s lane %d", kind, i)
				if l.wall {
					c.command("setblock 8 136 11 stone", "commands.setblock.success")
				}
				var id int32
				var events string
				ids := make([]int32, len(l.hp))
				c.observe = func(q conformance.Packet) {
					r := protocol.NewPacketReader(q.Data)
					switch q.ID {
					case server.IDPlaySpawnEntity:
						sp, ok := dfDecodeSpawn(q.Data)
						if !ok || sp.eid <= 0 {
							t.Fatal(label, "bad spawn", sp)
						}
						if sp.typ == mustEType(t, kind) && id == 0 {
							id = sp.eid
							return
						}
						j := int((sp.z - 8.5) / 2)
						if sp.typ != mustEType(t, "villager") || j < 0 || j >= len(ids) || sp.z != 8.5+2*float64(j) || ids[j] != 0 {
							t.Fatal(label, "body", sp, ids)
						}
						ids[j] = sp.eid
					case server.IDPlayDamageEvent:
						target, a := r.VarInt()
						k, b := r.VarInt()
						cause, d := r.VarInt()
						direct, e := r.VarInt()
						pos, f := r.Bool()
						j := slices.Index(ids, target)
						if a != nil || b != nil || d != nil || e != nil || f != nil || id == 0 || j < 0 || k != damageType || cause != id+1 || direct != id+1 || pos || r.Remaining() != 0 {
							t.Fatalf("%s damage %x bodies %v shaft %d", label, q.Data, ids, id)
						}
						events += fmt.Sprint(j)
					case server.IDPlayRemoveEntity:
						n, err := r.VarInt()
						if err != nil || n < 0 {
							t.Fatal(label, "remove", q.Data)
						}
						for range n {
							v, err := r.VarInt()
							if err != nil {
								t.Fatal(label, err)
							}
							if id != 0 && v == id {
								events += "R"
							}
						}
						if r.Remaining() != 0 {
							t.Fatal(label, "remove tail", q.Data)
						}
					}
				}
				for j := len(ids) - 1; j >= 0; j-- {
					c.command(fmt.Sprintf("summon villager 8.5 136 %g {Tags:[Line%d],NoAI:1b,NoGravity:1b,Silent:1b,Invulnerable:%t}", 8.5+float64(j)*2, j, l.immune&(1<<j) != 0), "commands.summon.success")
				}
				c.command(fmt.Sprintf("summon %s 8.5 136.3 7.75 {Tags:[LineShot],PierceLevel:%db,Motion:[0d,0d,%dd]}", kind, l.level, l.speed), "commands.summon.success")
				for tick, want := range l.events {
					c.advance(1)
					c.now()
					if id == 0 || slices.Contains(ids, 0) || events != want {
						t.Fatal(label, "tick", tick+1, "bodies", ids, "projectile", id, "events", events, want)
					}
					events = ""
				}
				for j, hp := range l.hp {
					sel := fmt.Sprintf("@e[tag=Line%d,limit=1]", j)
					if got := field(sel, "Health"); got != fmt.Sprintf("%d.0f", hp) {
						t.Fatal(label, j, "health", got, hp)
					}
				}
				if l.z == 0 {
					c.command("execute unless entity "+shot, "commands.execute.conditional.pass")
				} else {
					ground, dy, pierce := "0b", -.05, l.level
					if l.wall {
						ground, dy, pierce = "1b", 0, 0
					}
					if got := parseMotionBB(t, field(shot, "Pos")); got != (vec{8.5, 136.3, l.z}) {
						t.Fatal(label, "position", got, l.z)
					}
					if got := parseMotionBB(t, field(shot, "Motion")); got != (vec{0, dy, l.dz}) {
						t.Fatal(label, "velocity", got, l.dz)
					}
					if field(shot, "inGround") != ground || field(shot, "PierceLevel") != fmt.Sprintf("%db", pierce) {
						t.Fatal(label, "embed", field(shot, "inGround"), field(shot, "PierceLevel"))
					}
					if kind == "trident" && field(shot, "DealtDamage") != "1b" {
						t.Fatal(label, "unspent trident")
					}
				}
				if events != "" {
					t.Fatal(label, "late events", events)
				}
				c.observe = nil
				c.capture("kill @e[type=!player,distance=..64]")
				if l.wall {
					c.command("setblock 8 136 11 air", "commands.setblock.success")
				}
			}
		}
	})
}

// Rewind the live projectile after the hurt window. An edit can
// change the hit limit without making past bodies eligible again.
func TestShaftPiercingEditParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		c.command("tick rate 30", "commands.tick.rate.success")
		field := reboundFieldBB(t, c)
		const shot = "@e[tag=Rewind,limit=1]"
		type health = [3]int
		for _, l := range []struct {
			input, start string
			bodies       int
			edit, after  string
			hp           health
			survives     bool
		}{
			{"1b", "1b", 1, "", "1b", health{17, 10, 20}, false},
			{"1b", "1b", 2, "", "1b", health{14, 14, 20}, false},
			{"1b", "1b", 2, "3b", "3b", health{14, 14, 10}, true},
			{"2b", "2b", 2, "0b", "0b", health{14, 14, 10}, false},
			{"1b", "1b", 1, "0b", "0b", health{17, 10, 20}, false},
			{"1b", "1b", 1, "2b", "2b", health{17, 10, 10}, true},
			{"1b", "1b", 2, "1b", "1b", health{14, 14, 20}, false},
			{"0b", "0b", 0, "1b", "1b", health{10, 10, 20}, false},
			{"256", "0b", 0, "257", "1b", health{10, 10, 20}, false},
			{"-0.1d", "-1b", 0, "1.9d", "1b", health{10, 10, 20}, false},
			{"-1b", "-1b", 0, "-1b", "-1b", health{10, 20, 20}, false},
			{"1b", "1b", 0, "0b", "0b", health{10, 20, 20}, false},
		} {
			for j := range 3 {
				c.command(fmt.Sprintf("summon villager 8.5 136 %g {Tags:[Body%d],NoAI:1b,NoGravity:1b,Silent:1b}", 8.5+2*float64(j), j), "commands.summon.success")
			}
			speed := 1.5 * float64(l.bodies)
			c.command(fmt.Sprintf("summon arrow 8.5 136.3 7.75 {Tags:[Rewind],NoGravity:1b,Motion:[0d,0d,%gd],PierceLevel:%s}", speed, l.input), "commands.summon.success")
			checkHP := func(want health) {
				t.Helper()
				for j, v := range want {
					sel := fmt.Sprintf("@e[tag=Body%d,limit=1]", j)
					if got := field(sel, "Health"); got != fmt.Sprintf("%d.0f", v) {
						t.Fatal(l, j, got, v)
					}
				}
			}
			if got := field(shot, "PierceLevel"); got != l.start {
				t.Fatal(l, "loaded", got)
			}
			c.advance(1)
			hp := health{20, 20, 20}
			for j := range l.bodies {
				hp[j] -= 3 * l.bodies
			}
			checkHP(hp)
			if speed != 0 {
				c.command("data merge entity "+shot+" {Motion:[0d,0d,0d]}", "commands.data.entity.modified")
			}
			c.advance(12)
			checkHP(hp)
			tail := ""
			if l.edit != "" {
				tail = ",PierceLevel:" + l.edit
			}
			c.command("data merge entity "+shot+" {Pos:[8.5d,136.3d,7.75d],Motion:[0d,0d,5d]"+tail+"}", "commands.data.entity.modified")
			if got := field(shot, "PierceLevel"); got != l.after {
				t.Fatal(l, "edited", got)
			}
			c.advance(1)
			checkHP(l.hp)
			if l.survives {
				relData(t, c, "data get entity "+shot+" Pos", "[8.5d,136.3d,12.75d]")
				relData(t, c, "data get entity "+shot+" Motion", "[0.0d,0.0d,4.950000047683716d]")
			} else {
				c.command("execute unless entity "+shot, "commands.execute.conditional.pass")
			}
			c.capture("kill @e[type=!player,distance=..64]")
		}
	})
}
