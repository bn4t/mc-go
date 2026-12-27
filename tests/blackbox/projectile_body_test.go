//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type bodyDamageBB struct{ target, kind, cause, direct int32 }

func checkBodyTraceBB(t *testing.T, trace *contactTraceBB, damage []bodyDamageBB, target, origin int32, at, dir contactVecBB) {
	t.Helper()
	id := trace.id + 1
	var want []bodyDamageBB
	switch trace.kind {
	case "snowball", "egg", "ender_pearl":
		want = []bodyDamageBB{{target, 45, 0, id}}
	case "shulker_bullet":
		want = []bodyDamageBB{{target, 30, 0, id}}
	case "fireball", "small_fireball":
		want = []bodyDamageBB{{target, 47, id, id}}
	case "wither_skull":
		want = []bodyDamageBB{{target, 27, 0, 0}}
		if origin != 0 {
			want = append(want, bodyDamageBB{origin, 9, 0, id})
		}
	}
	if !slices.Equal(damage, want) {
		t.Fatalf("%s damage %v want %v", trace.label, damage, want)
	}
	if trace.kind == "fireball" && trace.radius != 0 || trace.kind == "wither_skull" && trace.radius != 1 {
		t.Fatal(trace.label, "radius", trace.radius)
	}
	switch trace.kind {
	case "dragon_fireball":
		// The splash is on the first intersected body. The cloud is
		// centered on the first villager from the surrounding section.
		var event protocol.Buffer
		event.Int(2006)
		event.Position(int32(math.Floor(at[0])), int32(math.Floor(at[1])), int32(math.Floor(at[2])))
		event.Int(1)
		event.Bool(false)
		if !bytes.Equal(trace.level, event.Bytes()) || !slices.Equal(trace.sequence, []string{"level", "spawn", "remove"}) || len(trace.births) != 1 {
			t.Fatalf("%s splash %x want %x sequence %v", trace.label, trace.level, event.Bytes(), trace.sequence)
		}
		sp := trace.births[0]
		if sp.typ != mustEType(t, "area_effect_cloud") || sp.x != 11.5 || sp.y != 136 || sp.z != 8.5 {
			t.Fatal(trace.label, "dragon breath", sp)
		}
	case "shulker_bullet":
		if !slices.Equal(trace.sequence, []string{"remove"}) {
			t.Fatal(trace.label, "bullet", trace.sequence)
		}
	default:
		trace.checkImpact(t, at, at, dir)
	}
}

func TestProjectileBodyContactParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		const shot = "@e[tag=BodyShot,limit=1]"
		c.command("worldborder set 40", "commands.worldborder.set.immediate")
		c.extra = append(c.extra, server.IDPlayDamageEvent)
		type vec = contactVecBB
		for _, kind := range contactTypesBB {
			for i, l := range []struct {
				x, z, speed, dy float64
				origin          bool
				// 0 misses, 1 strikes the nearer villager, 2 the farther one.
				target, steps int
			}{
				{6.5, 8.5, 7, 0, true, 1, 1},
				{8.5, 8.5, 5, 0, false, 2, 1},
				{8.2, 8.5, 5, 0, false, 2, 1},
				{8.19999998, 8.5, 5, 0, false, 1, 1},
				{8.19999999, 8.5, 5, 0, false, 2, 1},
				{6.5, 8.80000005, 7, 0, false, 1, 1},
				{6.5, 8.80000013, 7, 0, false, 0, 1},
				{8.5, 8.5, .125, 0, false, 0, 1},
				{6.5, 8.5, .5, 0, false, 1, 4},
				{6.5, 8.5, 7, .75, true, 1, 1},
			} {
				label := fmt.Sprintf("%s lane %d", kind, i)
				ids := [3]int32{}
				// Spawn the far one first so iteration order disagrees with
				// flight order. The two bodies are in the same section.
				for _, j := range []int{2, 1, 0} {
					if j == 0 && !l.origin {
						continue
					}
					x := [3]float64{6.5, 8.5, 11.5}[j]
					c.observe = func(q conformance.Packet) {
						if q.ID != server.IDPlaySpawnEntity {
							return
						}
						sp, ok := dfDecodeSpawn(q.Data)
						if !ok || sp.typ != mustEType(t, "villager") || sp.x != x || sp.y != 136 || sp.z != 8.5 || ids[j] != 0 {
							t.Fatal(label, "villager", sp)
						}
						ids[j] = sp.eid
					}
					c.command(fmt.Sprintf("summon villager %.1f 136 8.5 {Tags:[BodyProbe],NoAI:1b,NoGravity:1b,Silent:1b}", x), "commands.summon.success")
					c.now()
					if ids[j] <= 0 {
						t.Fatal(label, "missing body", j)
					}
				}
				o := contactTraceBB{label: label, kind: kind}
				var damage []bodyDamageBB
				c.observe = func(q conformance.Packet) {
					if q.ID != server.IDPlayDamageEvent {
						o.observe(t, q)
						return
					}
					r := protocol.NewPacketReader(q.Data)
					id, a := r.VarInt()
					k, b := r.VarInt()
					cause, d := r.VarInt()
					direct, e := r.VarInt()
					source, f := r.Bool()
					if a != nil || b != nil || d != nil || e != nil || f != nil || source || r.Remaining() != 0 || len(o.sequence) != 0 {
						t.Fatalf("%s damage %x after %v", label, q.Data, o.sequence)
					}
					damage = append(damage, bodyDamageBB{id, k, cause, direct})
				}
				c.command(fmt.Sprintf("summon %s %.10f 136.5 %.10f {Tags:[BodyShot],NoGravity:1b,Motion:[%gd,%gd,0d],acceleration_power:0d,ExplosionPower:0b}", kind, l.x, l.z, l.speed, l.dy), "commands.summon.success")
				if kind == "llama_spit" {
					l.target = 0
				}
				for step := 1; step <= l.steps; step++ {
					c.advance(1)
					c.now()
					if o.id <= 0 {
						t.Fatal(label, "no projectile")
					}
					if l.target == 0 || step < l.steps {
						c.command("execute if entity "+shot, "commands.execute.conditional.pass_count")
						if len(damage) != 0 || len(o.sequence) != 0 {
							t.Fatal(label, "unexpected impact", step, damage, o.sequence)
						}
						continue
					}
					c.command("execute unless entity "+shot, "commands.execute.conditional.pass")
					hit := vec{8.199999988079071, 136.5, l.z}
					if l.target == 2 {
						hit[0] = 11.199999988079071
					}
					if step == 4 {
						hit[0] = 8.099999986588955
					}
					if l.dy != 0 {
						hit[1] = 136.6821428558656
					}
					dir := vec{-1, 0, 0}
					if l.dy != 0 {
						length := math.Sqrt(l.speed*l.speed + l.dy*l.dy)
						dir = vec{-l.speed / length, -l.dy / length, 0}
					}
					checkBodyTraceBB(t, &o, damage, ids[l.target], ids[0], hit, dir)
				}
				c.observe = nil
				// Move each group clear before removing it. Dying bodies can
				// otherwise intersect the next shot for twenty simulation steps.
				c.capture("tp @e[tag=BodyProbe] 14.5 126 14.5")
				c.capture("kill @e[type=!player,distance=..26]")
			}
		}
	})
}
