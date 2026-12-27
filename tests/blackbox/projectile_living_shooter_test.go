//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
)

// Check both sides of the kill. A living shooter heals on a lethal
// skull hit. A fireball kill has no such effect. A spit can strike a
// second victim on the next step, never two on its first step.
func TestProjectileLivingShooterParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		c.command("worldborder set 80", "commands.worldborder.set.immediate")
		const shot = "@e[tag=BF,limit=1]"
		for i, row := range []struct {
			kind        string
			health      int
			boss, first string
		}{
			{"wither_skull", 5, "12.0f", ""}, {"wither_skull", 20, "7.0f", "10.527499f"},
			{"fireball", 5, "7.0f", ""}, {"llama_spit", 20, "7.0f", "19.0f"},
		} {
			owner := fmt.Sprintf("[I;31,-2,3,%d]", i+17)
			c.command("summon villager 6.5 136 15.5 {UUID:"+owner+",Tags:[Victim,Boss],Health:7f,NoAI:1b,NoGravity:1b}", "commands.summon.success")
			for j, x := range []float64{8.5, 11.5, 16.5} {
				c.command(fmt.Sprintf("summon villager %.1f 136 8.5 {Tags:[Victim,T%d],NoAI:1b,Health:%df,NoGravity:1b}", x, j, row.health), "commands.summon.success")
			}
			c.command("summon "+row.kind+" 6.5 136.5 8.5 {Tags:[BF],Owner:"+owner+",Motion:[7d,0d,0d],acceleration_power:0d,NoGravity:1b,ExplosionPower:0b}", "commands.summon.success")
			for step, x := range []string{"13.5", "20.430000066757202"} {
				c.advance(1)
				c.now()
				relData(t, c, "data get entity @e[tag=Boss,limit=1] Health", row.boss)
				if row.first == "" {
					c.command("execute unless entity @e[tag=T0]", "commands.execute.conditional.pass")
				} else {
					relData(t, c, "data get entity @e[tag=T0,limit=1] Health", row.first)
				}
				spare := fmt.Sprintf("%d.0f", row.health)
				relData(t, c, "data get entity @e[tag=T1,limit=1] Health", spare)
				if row.kind == "llama_spit" {
					relData(t, c, "data get entity "+shot+" Pos", "["+x+"d,136.5d,8.5d]")
					if step == 1 {
						spare = "19.0f"
					}
				} else {
					c.command("execute unless entity "+shot, "commands.execute.conditional.pass")
				}
				relData(t, c, "data get entity @e[tag=T2,limit=1] Health", spare)
			}
			c.capture("tp @e[tag=Victim] 14.5 126 14.5")
			c.capture("kill @e[type=!player,distance=..40]")
			c.advance(21)
		}
	})
}
