//go:build blackbox

package blackbox

import (
	"fmt"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The hit point keeps the other coordinates of the block trace's end.
// A maximum edge has a small inset, while the minimum is inclusive.
func TestWindChargeBorderParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("tp @s 8.5 132 8.5", "commands.teleport.success.location.single")
		c := &combatClock{t: t, peer: d.client, age: d.frozenAge, extra: []int32{0x24}}
		c.advance(10)
		c.command("worldborder center 8.0 8.0", "commands.worldborder.center.success")
		type vec = [3]float64
		type lane struct {
			x, z  float64
			v     vec
			wall  int
			tick  int // 0 means the shot survives two steps
			burst vec
		}
		const hi = 12.999990000000253
		for _, box := range []struct {
			diameter float64
			lanes    []lane
		}{
			{10, []lane{
				{13, 8, vec{1, 0, 0}, 0, 0, vec{}},
				{3, 8, vec{-1, 0, 0}, 0, 1, vec{2.75, 136.5, 8}},
				{3.5, 8, vec{-.5, 0, 0}, 0, 2, vec{2.75, 136.5, 8}},
				{3.5, 8, vec{-.5000001, 0, 0}, 0, 1, vec{2.75, 136.5, 8}},
				{12.5, 8, vec{.4999999, 0, 0}, 0, 2, vec{hi + .25, 136.5, 8}},
				{12.5, 8, vec{.5, 0, 0}, 0, 1, vec{hi + .25, 136.5, 8}},
				{12.999999, 8, vec{.4, 0, 0}, 0, 1, vec{hi + .25, 136.5, 8}},
				{12.5, 8, vec{1, 2, 0}, 0, 1, vec{hi, 138.75, 8}},
				{12.5, 8, vec{1, -2, 0}, 0, 1, vec{hi, 134.25, 8}},
				{12.5, 8, vec{1, 0, -2}, 0, 1, vec{hi, 136.5, 5.75}},
				{12.5, 12, vec{2, .5, 3}, 0, 1, vec{hi, 137, hi + .25}},
				{2, 8, vec{2, 0, 0}, 0, 0, vec{}},
				{13.5, 8.5, vec{-2, 0, 0}, 0, 0, vec{}},
				{11.5, 11.5, vec{3, 0, 3}, 0, 1, vec{hi, 136.5, hi + .25}},
				{4.5, 4.5, vec{-2, 0, -3}, 0, 1, vec{3, 136.5, 2.75}},
				{8.5, 12.5, vec{0, 0, 2}, 0, 1, vec{8.5, 136.5, hi + .25}},
				{11.25, 8, vec{4, .5, .5}, 12, 1, vec{11.75, 136.59375, 8.09375}},
				{11.25, 8, vec{4, .5, .5}, 13, 1, vec{hi + .25, 136.71875, 8.21875}},
				{11.25, 8, vec{4, .5, .5}, 14, 1, vec{hi + .25, 136.84375, 8.34375}},
				{11.25, 8, vec{4, .5, .5}, 15, 1, vec{hi + .25, 136.96875, 8.46875}},
			}},
			{10.5, []lane{
				{6.5, 8.5, vec{4, 0, 0}, 0, 2, vec{hi + .5, 136.5, 8.5}},
				{12.5, 7.5, vec{.5, 0, 0}, 0, 2, vec{hi + .5, 136.5, 7.5}},
				{12.5, 8.5, vec{2, .5, 1}, 0, 1, vec{hi + .5, 137, 9.5}},
				{4.5, 8.5, vec{-3, 0, 0}, 0, 1, vec{2.5, 136.5, 8.5}},
				{8.5, 12.5, vec{0, 0, 2}, 0, 1, vec{8.5, 136.5, hi + .5}},
				{11.5, 11.5, vec{3, 0, 3}, 0, 1, vec{hi + .25, 136.5, hi + .5}},
			}},
		} {
			c.command(fmt.Sprintf("worldborder set %g", box.diameter), "commands.worldborder.set.immediate")
			for _, kind := range []string{"wind_charge", "breeze_wind_charge"} {
				radius := float32(1.2)
				if kind == "breeze_wind_charge" {
					radius = 3
				}
				for i, l := range box.lanes {
					label := fmt.Sprintf("%g %s %d", box.diameter, kind, i)
					if l.wall != 0 {
						c.command(fmt.Sprintf("setblock %d 136 8 stone", l.wall), "commands.setblock.success")
					}
					var id int32
					var events []string
					var center vec
					c.observe = func(q conformance.Packet) {
						switch q.ID {
						case server.IDPlaySpawnEntity:
							sp, ok := dfDecodeSpawn(q.Data)
							if !ok || sp.typ != mustEType(t, kind) || id != 0 || sp.x != l.x || sp.y != 136.5 || sp.z != l.z {
								t.Fatalf("%s spawn %+v", label, sp)
							}
							id = sp.eid
						case 0x24:
							exp := decodeExplode(t, q.Data)
							if exp.radius != radius {
								t.Fatalf("%s radius %g", label, exp.radius)
							}
							center = vec{exp.x, exp.y, exp.z}
							events = append(events, "burst")
						case server.IDPlayRemoveEntity:
							r := protocol.NewPacketReader(q.Data)
							n, err := r.VarInt()
							if err != nil {
								t.Fatal(err)
							}
							for range n {
								removed, err := r.VarInt()
								if err != nil {
									t.Fatal(err)
								}
								if id == removed {
									events = append(events, "remove")
								}
							}
						}
					}
					const shot = "@e[tag=BorderWind,limit=1]"
					c.command(fmt.Sprintf("summon %s %.9f 136.5 %.9f {Tags:[BorderWind],Motion:[%gd,%gd,%gd],acceleration_power:0d}", kind, l.x, l.z, l.v[0], l.v[1], l.v[2]), "commands.summon.success")
					pos := vec{l.x, 136.5, l.z}
					for tick := 1; tick <= 2; tick++ {
						c.advance(1)
						c.now()
						if id <= 0 {
							t.Fatal(label, "missing pairing")
						}
						if tick == l.tick {
							c.command("execute unless entity "+shot, "commands.execute.conditional.pass")
							if strings.Join(events, " ") != "burst remove" || center != l.burst {
								t.Fatalf("%s tick %d %v burst %v want %v", label, tick, events, center, l.burst)
							}
							break
						}
						for j, v := range l.v {
							pos[j] += v
						}
						if len(events) != 0 {
							t.Fatalf("%s tick %d early %v at %v", label, tick, events, center)
						}
						if got := parseMotionBB(t, d.entityField(shot, "Pos")); got != pos {
							t.Fatalf("%s tick %d position %v want %v", label, tick, got, pos)
						}
					}
					c.observe = nil
					if l.tick == 0 {
						c.command("kill "+shot, "commands.kill.success.single")
					}
					if l.wall != 0 {
						c.command(fmt.Sprintf("setblock %d 136 8 air", l.wall), "commands.setblock.success")
					}
				}
			}
		}
	})
}
func TestWindChargeMovingBorderParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("tp @s 8.5 132 8.5", "commands.teleport.success.location.single")
		c := &combatClock{t: t, peer: d.client, age: d.frozenAge, extra: []int32{0x24}}
		c.advance(10)
		c.command("worldborder center 8.0 8.0", "commands.worldborder.center.success")
		c.command("worldborder set 10", "commands.worldborder.set.immediate")
		// Intermediate frames use the preceding diameter. The last
		// interpolation frame already uses the target.
		for _, phase := range []struct {
			size  int
			key   string
			radii []float64
		}{
			{18, "grow", []float64{5, 6, 7, 9, 9, 9}},
			{10, "shrink", []float64{9, 8, 7, 5, 5, 5}},
		} {
			c.command(fmt.Sprintf("worldborder set %d 4t", phase.size), "commands.worldborder.set."+phase.key)
			for tick, r := range phase.radii {
				var blasts []float64
				c.observe = func(q conformance.Packet) {
					if q.ID == 0x24 {
						b := decodeExplode(t, q.Data)
						blasts = append(blasts, b.x)
					}
				}
				for _, dx := range []int{10, -10} {
					c.command(fmt.Sprintf("summon wind_charge 8.5 136.5 8.5 {Tags:[WF],Motion:[%dd,0d,0d],acceleration_power:0d}", dx), "commands.summon.success")
				}
				c.advance(1)
				c.command("execute unless entity @e[tag=WF]", "commands.execute.conditional.pass")
				want := [2]float64{8 + r - float64(float32(.00001)) + .25, 8 - r - .25}
				if len(blasts) != 2 || blasts[0] != want[0] || blasts[1] != want[1] {
					t.Fatalf("%s step %d burst X %v want %v", phase.key, tick+1, blasts, want)
				}
			}
		}
	})
}
