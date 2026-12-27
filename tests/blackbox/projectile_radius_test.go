//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestGhastPowerParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.command("difficulty normal")
		d.command("gamemode survival @s")
		d.require("effect give @s resistance 300 4 true", "commands.effect.give.success.single")
		d.require("tp @s 10.5 132 4.5", "commands.teleport.success.location.single")
		c := &combatClock{t: t, peer: d.client, age: d.frozenAge}
		c.advance(10)
		const shooter = "@e[type=ghast,tag=Shooter,limit=1]"
		const shot = "@e[type=fireball,limit=1]"
		for _, l := range []struct{ opt, want string }{
			{"", "1b"}, {",ExplosionPower:0b", "0b"}, {",ExplosionPower:258", "2b"}, {",ExplosionPower:-0.5d", "-1b"},
		} {
			var owner, ball int32
			c.observe = func(q conformance.Packet) {
				if q.ID != server.IDPlaySpawnEntity {
					return
				}
				sp, ok := dfDecodeSpawn(q.Data)
				if !ok {
					t.Fatal("bad add_entity")
				}
				switch sp.typ {
				case mustEType(t, "ghast"):
					owner = sp.eid
				case mustEType(t, "fireball"):
					if owner <= 0 || sp.data != owner || ball != 0 {
						t.Fatal(l, owner, ball, sp)
					}
					ball = sp.eid
				}
			}
			c.command(fmt.Sprintf("summon ghast 10.5 132 17.5 {Tags:[Shooter],attributes:[{id:\"minecraft:flying_speed\",base:0.0d}],PersistenceRequired:1b%s}", l.opt), "commands.summon.success")
			c.now()
			if owner <= 0 {
				t.Fatal("no ghast", l)
			}
			if got := d.entityField(shooter, "ExplosionPower"); got != l.want {
				t.Fatal("ghast", l, got)
			}
			c.advance(19)
			for i := 0; i < 100 && ball == 0; i++ {
				c.advance(1)
				c.now()
			}
			if ball <= 0 {
				t.Fatal("missing shot", l)
			}
			c.observe = nil
			if got := d.entityField(shot, "ExplosionPower"); got != l.want {
				t.Fatal("fireball", l, got)
			}
			c.command("kill "+shot, "commands.kill.success.single")
			c.command("kill "+shooter, "commands.kill.success.single")
			c.advance(22)
		}
	})
}

func TestFireballPowerParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("tp @s 4.5 132 4.5", "commands.teleport.success.location.single")
		c := &combatClock{t: t, peer: d.client, age: d.frozenAge, extra: []int32{0x24}}
		c.advance(10)
		c.command("worldborder center 8.0 8.0", "commands.worldborder.center.success")
		c.command("worldborder set 10", "commands.worldborder.set.immediate")
		const shot = "@e[tag=PowerCheck,limit=1]"
		type powerCase struct {
			tag  string
			want int8
		}
		for _, kind := range []string{"fireball", "ghast"} {
			check := func(l powerCase) {
				t.Helper()
				if got := d.entityField(shot, "ExplosionPower"); got != fmt.Sprintf("%db", l.want) {
					t.Fatal(kind, l, "ExplosionPower", got)
				}
				d.require("execute unless data entity "+shot+" explosion_power", "commands.execute.conditional.pass")
			}
			// Use a fixed border face for the radius measurement and keep
			// even a power-three burst clear of the observer and platform.
			for _, l := range []powerCase{
				{"", 1}, {",ExplosionPower:0b", 0}, {",ExplosionPower:1b", 1},
				{",ExplosionPower:2b", 2}, {",ExplosionPower:3", 3}, {",ExplosionPower:0.5f", 0},
				{",ExplosionPower:1.5d", 1}, {",ExplosionPower:-1b", -1},
				{",ExplosionPower:257", 1}, {",ExplosionPower:\"2\"", 1},
				{",explosion_power:2.5f", 1}, {",ExplosionPower:2b,explosion_power:3.5f", 2},
				{",ExplosionPower:256", 0}, {",ExplosionPower:1.9999f", 1}, {",ExplosionPower:3L", 3},
			} {
				c.command(fmt.Sprintf("summon %s 12.5 146.5 8.5 {Tags:[PowerCheck],Motion:[1d,0d,0d],NoAI:1b,acceleration_power:0d%s}", kind, l.tag), "commands.summon.success")
				check(l)
				if kind == "ghast" {
					c.command("kill "+shot, "commands.kill.success.single")
					c.advance(21)
					continue
				}
				count := 0
				c.observe = func(q conformance.Packet) {
					if q.ID == 0x24 {
						e := decodeExplode(t, q.Data)
						count++
						if e.x != 12.999990000000253 || e.y != 146.5 || e.z != 8.5 || e.radius != float32(l.want) || l.want <= 0 && e.blockCount != 0 {
							t.Fatal(l, "impact", e)
						}
					}
				}
				c.advance(1)
				c.now()
				c.observe = nil
				if count != 1 {
					t.Fatal(l, "explosions", count)
				}
				c.command("execute unless entity "+shot, "commands.execute.conditional.pass")
			}
			c.command("summon "+kind+" 8.5 136 8.5 {Tags:[PowerCheck],NoAI:1b,ExplosionPower:2b}", "commands.summon.success")
			for _, l := range []powerCase{
				{"-0.5f", -1}, {"-1.5d", -2}, {"130s", -126}, {"-128", -128}, {"-1000L", 24},
				{"123.987d", 123}, {"-0.000001d", -1}, {"32768", 0}, {"2147483651L", 3},
				{"-2147483653L", -5}, {"2147483651d", -1}, {"128.00001f", -128},
				{"-128.00001d", 127}, {"1b", 1}, {"\"2\"", 1}, {"0b", 0}, {"{}", 1},
				{"256", 0}, {"true", 1}, {"false", 0}, {"", 1}, {"", 1}, {"3b", 3},
			} {
				cmd := "data merge entity " + shot + " {ExplosionPower:" + l.tag + "}"
				if l.tag == "" {
					cmd = "data remove entity " + shot + " ExplosionPower"
				}
				c.command(cmd, "commands.data.entity.modified")
				check(l)
			}
			c.command("kill "+shot, "commands.kill.success.single")
		}
	})
}
