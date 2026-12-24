//go:build blackbox

package blackbox

import "testing"

// Read all three typed values on the same frozen frame. A wrapped Fire
// can look correct when saved as a short yet miss the next damage tick.
func TestMobBurnTimersParity(t *testing.T) {
	runMobAirProbe(t, "MobBurn", func(p *mobAirProbe) {
		t := p.t
		spawn := func(tag, kind string, x float64, raw string) {
			t.Helper()
			p.spawn(tag, kind, x, -60, "NoAI:1b,NoGravity:1b,"+raw)
		}
		// Horses and their relatives can heal 1 HP at random even with NoAI.
		// Keep the camel controls at full health and use cows for repeat hits.
		spawn("warm", "cow", -4.5, "Fire:41s,HurtTime:3s")
		spawn("last", "camel", -1.5, "Fire:1s,HurtTime:1s")
		spawn("cold", "camel", 1.5, "Fire:-8s,HurtTime:-4s")
		spawn("immune", "blaze", 4.5, "Fire:20s,HurtTime:10s")
		spawn("wrap", "cow", 7.5, "Fire:65556,HurtTime:65539")
		spawn("floor", "camel", 10.5, "Fire:-0.75d,HurtTime:3.75d")
		spawn("invul", "camel", 13.5, "Fire:20s,Invulnerable:1b")
		spawn("piggy", "pig", 16.5, "Fire:40s,HurtTime:12s")
		spawn("edited", "cow", 19.5, `Fire:"invalid",HurtTime:"invalid"`)
		check := func(tag string, fire, hurt int16, hp float32) {
			t.Helper()
			row := p.query(p.ids[tag], nil)
			if row["Fire"] != fire || row["HurtTime"] != hurt || row["Health"] != hp {
				t.Errorf("%s at tick %d: fire=%v hurt=%v hp=%v, want %d %d %g", tag, p.tick, row["Fire"], row["HurtTime"], row["Health"], fire, hurt, hp)
			}
		}
		check("warm", 41, 3, 10)
		check("last", 1, 1, 32)
		check("cold", -8, -4, 32)
		check("immune", 20, 10, 20)
		check("wrap", 20, 3, 10)
		check("floor", -1, 3, 32)
		check("invul", 20, 0, 32)
		check("piggy", 40, 12, 10)
		check("edited", 0, 0, 10)
		p.at(1)
		check("warm", 40, 2, 10)
		check("last", 0, 0, 32)
		check("cold", 0, -4, 32)
		check("immune", 0, 9, 20)
		check("wrap", 19, 9, 9)
		check("floor", 0, 2, 32)
		check("invul", 19, 0, 32)
		check("piggy", 39, 9, 9)
		p.at(2)
		check("warm", 39, 9, 9)
		check("wrap", 18, 8, 9)
		p.at(21)
		check("warm", 20, 0, 9)
		check("piggy", 19, 9, 8)
		check("invul", 0, 0, 32)
		check("wrap", 0, 0, 9)
		p.at(22)
		check("warm", 19, 9, 8)
		p.at(42)
		check("warm", 0, 0, 8)
		check("wrap", 0, 0, 9)
		check("piggy", 0, 0, 8)
		edit := func(args string) {
			t.Helper()
			movingBorderReply(t, p.command("data "+args), "commands.data.entity.modified")
		}
		edit("merge entity @e[tag=edited,limit=1] {Fire:40s,HurtTime:11s}")
		edit("merge entity @e[tag=warm,limit=1] {Fire:-1.5f,HurtTime:-1.2d}")
		edit("merge entity @e[tag=last,limit=1] {Fire:65565,HurtTime:65559L}")
		check("edited", 40, 11, 10)
		check("warm", -2, -2, 8)
		check("last", 29, 23, 32)
		p.at(43)
		check("edited", 39, 9, 9)
		check("warm", 0, -2, 8)
		check("last", 28, 22, 32)
		edit("remove entity @e[tag=last,limit=1] Fire")
		check("last", 0, 22, 32)
		edit("remove entity @e[tag=last,limit=1] HurtTime")
		check("last", 0, 0, 32)
		edit(`merge entity @e[tag=edited,limit=1] {Fire:"wrong",HurtTime:"wrong"}`)
		check("edited", 0, 0, 9)
	})
}
