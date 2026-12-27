//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
)

func TestMobExplosionCountParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {

		d.require("tp @s 4.5 132 4.5", "commands.teleport.success.location.single")
		c := &combatClock{t: t, peer: d.client, age: d.frozenAge, extra: []int32{0x24}}
		c.advance(10)
		c.command("worldborder center 8.0 8.0", "commands.worldborder.center.success")
		c.command("worldborder set 10", "commands.worldborder.set.immediate")
		for _, grief := range []bool{false, true} {
			c.command(fmt.Sprintf("gamerule mob_griefing %t", grief), "commands.gamerule.set")
			for _, wall := range []string{"air", "white_wool", "obsidian"} {
				for _, kind := range []string{"fireball", "wither_skull", "creeper"} {
					for _, power := range []int{0, 1, 2, 3} {
						if kind == "wither_skull" && power != 1 {
							continue
						}
						hits := 0
						label := fmt.Sprintf("grief %t %s %s power %d", grief, wall, kind, power)
						d.command("fill 7 144 7 14 149 10 air")
						d.command("setblock 13 146 8 " + wall)
						if !d.matches("if block 13 146 8 " + wall) {
							t.Fatal(label, "initial wall")
						}

						c.observe = func(q conformance.Packet) {
							if q.ID != 0x24 {
								return
							}
							b := decodeExplode(t, q.Data)
							hits++
							x := 12.999990000000253
							if kind == "creeper" {
								x = 12.5
							}
							particle := int32(30)
							if grief && power >= 2 {
								particle = 29
							}
							if b.radius != float32(power) || b.x != x || b.y != 146.5 || b.z != 8.5 || b.hasKB || b.particleID != particle || b.soundHolder != 700 || fmt.Sprintf("%x", b.blockParticles) != "02423f0000003f80000001453f8000003f80000001" {
								t.Fatal(label, "explosion", b)
							}
							// Each ray has independent random strength. The count falls
							// between the sets reached by the shortest and longest rays.
							lo, hi := mobBlastCountBoundsBB(kind, wall, power)
							if b.blockCount < lo || b.blockCount > hi {
								t.Fatal(label, "sampled", b.blockCount, "want", lo, hi)
							}
						}
						tag := fmt.Sprintf("Motion:[1d,0d,0d],acceleration_power:0d,ExplosionPower:%db", power)
						if kind == "creeper" {
							tag = fmt.Sprintf("NoAI:1b,NoGravity:1b,ExplosionRadius:%db,Fuse:1s,ignited:1b", power)
						}
						c.command("summon "+kind+" 12.5 146.5 8.5 {Tags:[BlastProbe],"+tag+"}", "commands.summon.success")
						c.advance(2)
						c.now()
						c.observe = nil
						keep := !grief || power == 0 || wall != "white_wool"
						if hits != 1 || d.matches("if block 13 146 8 "+wall) != keep {
							t.Fatal(label, "explosions", hits, "want retained", keep)
						}
						c.command("execute unless entity @e[tag=BlastProbe]", "commands.execute.conditional.pass")
						d.command("kill @e[type=!player,distance=..36]")
					}
				}
			}
		}
	})
}

// The projectile strikes just inside a cell face. A creeper
// explodes at the center of the next cell to the west.
// At radius one in air all center-origin rays together reach
// exactly 27 cells, including with block destruction disabled.
func mobBlastCountBoundsBB(kind, wall string, power int) (int32, int32) {
	center := kind == "creeper"
	var bounds [4][2]int32
	switch wall {
	case "air":
		if center {
			bounds = [4][2]int32{{}, {27, 27}, {81, 275}, {179, 823}}
		} else {
			bounds = [4][2]int32{{}, {18, 36}, {60, 248}, {166, 796}}
		}
	case "white_wool":
		if center {
			bounds = [4][2]int32{{}, {26, 27}, {72, 261}, {169, 785}}
		} else {
			bounds = [4][2]int32{{}, {10, 27}, {39, 207}, {117, 630}}
		}
	case "obsidian":
		if center {
			bounds = [4][2]int32{{}, {26, 26}, {71, 260}, {168, 758}}
		} else {
			bounds = [4][2]int32{{}, {9, 18}, {30, 124}, {83, 398}}
		}
	}
	return bounds[power][0], bounds[power][1]
}
