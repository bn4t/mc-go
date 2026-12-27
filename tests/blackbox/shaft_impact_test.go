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

// A ray can cross both villagers, start inside one, or pass just
// beyond their sides. Alternate spawn order and keep the shooter
// off the flight line so both ordering and knockback are observable.
func TestShaftLivingContactParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		c.extra = append(c.extra, server.IDPlayDamageEvent)
		c.command("tick rate 30", "commands.tick.rate.success")
		field := reboundFieldBB(t, c)
		uuid := field("@s", "UUID")
		const shot = "@e[tag=Shaft,limit=1]"
		type vec = [3]float64
		for _, kind := range []string{"arrow", "spectral_arrow", "trident"} {
			for i, l := range []struct {
				x, start, speed float64
				target, damage  int // -1 rejected, 0 missed, 1 near, 2 far
				tag             string
			}{
				{8.5, 7.75, .5, 1, 1, ""},
				{8.5, 7.75, .501, 1, 2, ""},
				{8.5, 7.75, 1.001, 1, 3, ""},
				{8.5, 7.75, 1.51, 1, 4, ""},
				{8.5, 7.75, 2.01, 1, 5, ""},
				{8.5, 7.75, 3, 1, 6, ""},
				{8.5, 7.75, 3, 1, 6, ",Owner:[I;60,40,33,1]"},
				{8.5, 7.75, 3, 1, 6, ""},
				{8.5, 8.5, 2, 2, 4, ""},
				{8.5, 8.5, 2, 2, 4, ""},
				{8.81, 7.75, 2, 0, 0, ""},
				{8.79, 7.75, 2, 1, 4, ""},
				{8.5, 7.75, 2, -1, 0, ""},
				{8.5, 7.75, 4, 1, 8, ""},
				{8.5, 7.75, .50000002, 1, 1, ""},
				{8.5, 7.75, .50000003, 1, 2, ""},
				{8.5, 7.75, 1.5, 1, 3, ",damage:1.333333334d"},
				{8.5, 7.75, .451, 1, 0, ",damage:0d"},
			} {
				label := fmt.Sprintf("%s lane %d", kind, i)
				var ids [3]int32
				var owner int32
				if i%2 == 1 {
					owner = c.peer.EntityID
					l.tag += ",Owner:" + uuid
				}
				var hits []bodyDamageBB
				removed := 0
				c.observe = func(q conformance.Packet) {
					r := protocol.NewPacketReader(q.Data)
					switch q.ID {
					case server.IDPlaySpawnEntity:
						sp, ok := dfDecodeSpawn(q.Data)
						if !ok {
							t.Fatal(label, "spawn", q.Data)
						}
						var j int
						switch {
						case sp.typ == mustEType(t, "villager") && sp.z == 8.5:
							j = 1
						case sp.typ == mustEType(t, "villager") && sp.z == 10.5:
							j = 2
						case sp.typ == mustEType(t, kind) && sp.data == owner && sp.x == l.x && sp.z == l.start:
						default:
							t.Fatal(label, "unexpected spawn", sp)
						}
						if ids[j] != 0 || sp.eid <= 0 {
							t.Fatal(label, "id", sp, ids)
						}
						ids[j] = sp.eid
					case server.IDPlayDamageEvent:
						id, a := r.VarInt()
						k, b := r.VarInt()
						cause, d := r.VarInt()
						direct, e := r.VarInt()
						source, f := r.Bool()
						if a != nil || b != nil || d != nil || e != nil || f != nil || source || r.Remaining() != 0 || removed != 0 {
							t.Fatalf("%s damage %x after %d removals", label, q.Data, removed)
						}
						hits = append(hits, bodyDamageBB{id, k, cause, direct})
					case server.IDPlayRemoveEntity:
						n, err := r.VarInt()
						if err != nil || n < 0 {
							t.Fatal(label, "remove", q.Data)
						}
						for range n {
							id, err := r.VarInt()
							if err != nil {
								t.Fatal(label, "remove", err)
							}
							if ids[0] != 0 && id == ids[0] {
								removed++
							}
						}
						if r.Remaining() != 0 {
							t.Fatal(label, "remove tail", q.Data)
						}
					}
				}
				near := fmt.Sprintf("summon villager 8.5 136 8.5 {Tags:[Near],NoAI:1b,NoGravity:1b,Silent:1b,Invulnerable:%t}", l.target < 0 || i == 7)
				far := "summon villager 8.5 136 10.5 {Tags:[Far],NoAI:1b,NoGravity:1b,Silent:1b}"
				if i%2 == 0 {
					near, far = far, near
				}
				c.command(near, "commands.summon.success")
				c.command(far, "commands.summon.success")
				c.command(fmt.Sprintf("summon %s %g 136.3 %g {Tags:[Shaft],Motion:[0d,0d,%gd]%s}", kind, l.x, l.start, l.speed, l.tag), "commands.summon.success")
				c.advance(1)
				c.now()
				if ids[0] == 0 || ids[1] == 0 || ids[2] == 0 {
					t.Fatal(label, "missing spawn", ids)
				}
				var want []bodyDamageBB
				wantRemoved := 0
				if l.target > 0 {
					var damageType int32
					if kind == "trident" {
						damageType = 46
						l.damage = 8
					} else {
						wantRemoved = 1
					}
					cause := owner
					if cause == 0 {
						cause = ids[0]
					}
					want = []bodyDamageBB{{ids[l.target], damageType, cause + 1, ids[0] + 1}}
				}
				for j, sel := range []string{"@e[tag=Near,limit=1]", "@e[tag=Far,limit=1]"} {
					hp, impulse := 20, vec{}
					if j+1 == l.target {
						hp -= l.damage
						impulse[2] = .4000000059604645
					}
					if got := field(sel, "Health"); got != fmt.Sprintf("%d.0f", hp) {
						t.Fatal(label, sel, "health", got, hp)
					}
					if got := parseMotionBB(t, field(sel, "Motion")); got != impulse {
						t.Fatal(label, sel, "motion", got, impulse)
					}
				}
				if wantRemoved > 0 {
					c.command("execute unless entity "+shot, "commands.execute.conditional.pass")
				} else {
					z, v := l.start+l.speed, l.speed
					spent := "0b"
					if l.target != 0 {
						z = 8.199999988079071
						if l.target == 2 {
							z = 10.199999988079071
						}
						if kind == "trident" {
							spent = "1b"
							v *= -.01
						} else {
							v *= -.1
						}
					}
					position, velocity := vec{l.x, 136.3, z}, vec{0, -.05, v * float64(float32(.99))}
					for tick := 1; tick <= 2; tick++ {
						if tick == 2 {
							c.advance(1)
							position[1] += velocity[1]
							position[2] += velocity[2]
							velocity[1] = velocity[1]*float64(float32(.99)) - .05
							velocity[2] *= float64(float32(.99))
						}
						if got := parseMotionBB(t, field(shot, "Pos")); got != position {
							t.Fatal(label, tick, "pos", got, position)
						}
						if got := parseMotionBB(t, field(shot, "Motion")); got != velocity {
							t.Fatal(label, tick, "motion", got, velocity)
						}
						if kind == "trident" && field(shot, "DealtDamage") != spent {
							t.Fatal(label, tick, "spent", spent)
						}
					}
				}
				c.now()
				c.observe = nil
				if !slices.Equal(hits, want) || removed != wantRemoved {
					t.Fatal(label, "damage", hits, want, "removal", removed, wantRemoved)
				}
				c.capture("kill @e[type=!player,distance=..64]")
			}
		}
	})
}

// A loaded lifetime does not count toward time at this contact.
// A fireball consumes the trident's hit, a breeze only turns it.
func TestTridentSpentParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		field := reboundFieldBB(t, c)
		c.command("tick rate 30", "commands.tick.rate.success")
		const shot = "@e[tag=Rest,limit=1]"
		c.command("setblock 8 136 8 stone", "commands.setblock.success")
		for _, l := range []struct {
			start  float64
			ground bool
			life   int
		}{
			{7.75, false, 0}, {7.75, false, 55}, {8.25, true, 0}, {8.25, true, 50},
		} {
			c.command(fmt.Sprintf("summon trident 8.5 136.3 %g {Tags:[Rest],inGround:%t,life:%ds,Motion:[0d,0d,1d]}", l.start, l.ground, l.life), "commands.summon.success")
			for j := 1; j <= 8; j++ {
				c.advance(1)
				rest := j
				if !l.ground {
					rest--
				}
				spent := "0b"
				if rest >= 6 {
					spent = "1b"
				}
				if field(shot, "inGround") != "1b" || field(shot, "DealtDamage") != spent || field(shot, "life") != fmt.Sprintf("%ds", l.life+rest) {
					t.Fatal(l, j, field(shot, "inGround"), field(shot, "DealtDamage"), field(shot, "life"))
				}
			}
			c.command("kill "+shot, "commands.kill.success.single")
		}
		c.command("setblock 8 136 8 air", "commands.setblock.success")
		for _, l := range []struct {
			kind, initial, want string
			at, velocity        float64
		}{
			{"villager", "1b", "1b", 8.75, .9900000095367432},
			{"fireball", "1b", "1b", 8.75, .9900000095367432},
			{"fireball", "0b", "1b", 8, -.009900000095367432},
			{"breeze", "0b", "0b", 8.199999988079071, -.4950000047683716},
			{"villager", "0b", "1b", 8.199999988079071, -.009900000095367432},
		} {
			c.command("summon "+l.kind+" 8.5 136 8.5 {Tags:[Guard],NoAI:1b,NoGravity:1b,Silent:1b,acceleration_power:0d}", "commands.summon.success")
			c.command("summon trident 8.5 136.3 7.75 {Tags:[Rest],DealtDamage:"+l.initial+",Motion:[0d,0d,1d]}", "commands.summon.success")
			c.advance(1)
			pos := parseMotionBB(t, field(shot, "Pos"))
			motion := parseMotionBB(t, field(shot, "Motion"))
			if pos != ([3]float64{8.5, 136.3, l.at}) || motion != ([3]float64{0, -.05, l.velocity}) || field(shot, "DealtDamage") != l.want {
				t.Fatal(l, pos, motion, field(shot, "DealtDamage"))
			}
			if l.kind == "villager" {
				hp := "12.0f"
				if l.initial == "1b" {
					hp = "20.0f"
				}
				if got := field("@e[tag=Guard,limit=1]", "Health"); got != hp {
					t.Fatal(l, got, hp)
				}
			}
			c.capture("kill @e[type=!player,distance=..64]")
		}
	})
}
