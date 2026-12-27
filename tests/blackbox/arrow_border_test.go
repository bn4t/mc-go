//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const edgeArrowSelector = "@e[tag=EdgeArrow,limit=1]"

// The world is frozen between steps but the tracker still runs.
// Keep each flight under its ordinary 20-frame update interval
// so the stream contains only contact-driven updates.
func newArrowClock(t *testing.T, d *respawnBlockDriver) *combatClock {
	t.Helper()
	c := &combatClock{t: t, peer: d.client, age: d.frozenAge, extra: []int32{server.IDPlayEntityMotion, server.IDPlayEntityMetadata}}
	c.advance(10)
	c.command("tick rate 8", "commands.tick.rate.success")
	return c
}

// Observe pairing and the exact movement stream during command replies
// too. The tracker can send the new velocity before the next world step.
func fireTestArrow(t *testing.T, c *combatClock, label, kind string, start, vel [3]float64, extra string) func(tick int, want []string, due bool) {
	t.Helper()
	var id int32
	var events []string
	c.observe = func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlaySpawnEntity:
			sp, ok := dfDecodeSpawn(p.Data)
			if !ok || sp.typ != mustEType(t, kind) || id != 0 || sp.x != start[0] || sp.y != start[1] || sp.z != start[2] {
				t.Fatalf("%s spawn %+v", label, sp)
			}
			id = sp.eid
		case server.IDPlayEntityMotion, server.IDPlayEntityMetadata:
			r := protocol.NewPacketReader(p.Data)
			target, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if target == id {
				b, err := r.Read(r.Remaining())
				if err != nil {
					t.Fatal(err)
				}
				prefix := "M"
				if p.ID == server.IDPlayEntityMetadata {
					prefix = "D"
				}
				events = append(events, fmt.Sprintf("%s%x", prefix, b))
			}
		}
	}

	c.command(fmt.Sprintf("summon %s %.9f %.9f %.9f {Tags:[EdgeArrow],Motion:[%gd,%gd,%gd]%s}", kind, start[0], start[1], start[2], vel[0], vel[1], vel[2], extra), "commands.summon.success")

	return func(tick int, want []string, due bool) {
		t.Helper()
		if id <= 0 {
			t.Fatal(label, "missing pairing")
		}
		if len(events) > len(want) || !slices.Equal(events, want[:len(events)]) || due && len(events) != len(want) {
			t.Fatalf("%s tick %d update stream %v want %v due %t", label, tick, events, want, due)
		}
	}
}

func readTestArrow(t *testing.T, c *combatClock) map[string]any {
	t.Helper()
	args := c.command("data get entity "+edgeArrowSelector, "commands.data.entity.query")
	if len(args) != 2 {
		t.Fatal("missing arrow data")
	}
	r := snbtReader{s: mobKBComponentTextBB(args[1])}
	m, ok := r.value().(map[string]any)
	if !ok || r.truncated {
		t.Fatalf("bad arrow data %s", r.s)
	}
	return m
}

func checkArrowTravel(t *testing.T, label string, tick int, m map[string]any, pos, velocity [3]float64) {
	t.Helper()
	check := func(key string, v [3]float64) {
		t.Helper()
		if !reflect.DeepEqual(m[key], []any{v[0], v[1], v[2]}) {
			t.Fatalf("%s tick %d %s got %v want %v", label, tick, key, m[key], v)
		}
	}
	check("Pos", pos)
	check("Motion", velocity)
}

// Observe the exact contact point and the first outgoing velocity.
// Track the entire interval from contact through the next tick. A
// tracker pass can run in between two commands, even with time frozen.
func TestArrowBorderBounceParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("tp @s 8.5 132 8.5", "commands.teleport.success.location.single")
		c := newArrowClock(t, d)
		c.command("worldborder center 8.0 8.0", "commands.worldborder.center.success")
		c.command("worldborder set 10", "commands.worldborder.set.immediate")
		type vec = [3]float64
		const hi = 12.999990000000253
		cases := []struct {
			x, z       float64
			v          vec
			wall, tick int
			point      vec
		}{
			{13, 8, vec{1, 0, 0}, 0, 0, vec{}},
			{2, 8, vec{2, 0, 0}, 0, 0, vec{}},
			{3, 8, vec{-1, 0, 0}, 0, 1, vec{3, 136.5, 8}},
			{3.5, 8, vec{-.5, 0, 0}, 0, 2, vec{3, 136.45, 8}},
			{3.5, 8, vec{-.5000001, 0, 0}, 0, 1, vec{3, 136.5, 8}},
			{12.5, 8, vec{.4999999, 0, 0}, 0, 2, vec{hi, 136.45, 8}},
			{12.5, 8, vec{.5, 0, 0}, 0, 1, vec{hi, 136.5, 8}},
			{6.5, 8.5, vec{4, 0, 0}, 0, 2, vec{hi, 136.45, 8.5}},
			{12.5, 8, vec{1, 2, 0}, 0, 1, vec{hi, 138.5, 8}},
			{12.5, 8, vec{1, -2, 0}, 0, 1, vec{hi, 134.5, 8}},
			{12.5, 8, vec{1, 0, -2}, 0, 1, vec{hi, 136.5, 6}},
			{12.5, 12, vec{2, .5, 3}, 0, 1, vec{hi, 137, hi}},
			{4.5, 4.5, vec{-2, 0, -3}, 0, 1, vec{3, 136.5, 3}},
			{11.25, 8, vec{4, .5, .5}, 12, 1, vec{11.949999999254942, 136.54374999925494, 8.043749999254942}},
			{11.25, 8, vec{4, .5, .5}, 13, 1, vec{hi, 136.71875, 8.21875}},
			{11.25, 8, vec{4, .5, .5}, 14, 1, vec{hi, 136.84375, 8.34375}},
			{11.25, 8, vec{4, .5, .5}, 15, 1, vec{hi, 136.96875, 8.46875}},
		}
		for _, kind := range []string{"arrow", "spectral_arrow", "trident"} {
			for i, l := range cases {
				label := fmt.Sprintf("%s trial %d", kind, i)
				if l.wall != 0 {
					c.command(fmt.Sprintf("setblock %d 136 8 stone", l.wall), "commands.setblock.success")
				}
				pos, v := vec{l.x, 136.5, l.z}, l.v
				check := fireTestArrow(t, c, label, kind, pos, v, "")
				var want []string
				for tick := 1; tick <= max(2, l.tick+1); tick++ {
					c.advance(1)
					c.now()

					if tick == l.tick {
						pos = l.point
						for j := range v {
							v[j] *= -.1
						}
					} else {
						for j := range v {
							pos[j] += v[j]
						}
					}
					if l.wall == 12 {
						v = vec{}
					} else {
						for j := range v {
							v[j] *= float64(float32(.99))
						}
						v[1] -= .05
					}
					checkArrowTravel(t, label, tick, readTestArrow(t, c), pos, v)
					if tick == l.tick {
						want = []string{fmt.Sprintf("M%x", lpVec3(v[0], v[1], v[2]))}
						if l.wall == 12 {
							want = []string{"M00", "D0a0801ff"}
						}
					}
					check(tick, want, tick > l.tick)
				}
				c.observe = nil
				d.require("kill "+edgeArrowSelector, "commands.kill.success.single")
				if l.wall != 0 {
					c.command(fmt.Sprintf("setblock %d 136 8 air", l.wall), "commands.setblock.success")
				}
			}
		}
	})
}

func TestArrowShapeContactParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("tp @s 8.5 132 8.5", "commands.teleport.success.location.single")
		c := newArrowClock(t, d)
		// Rest coordinates are from the official server, including the
		// single-precision inset. A zero denotes an unobstructed passage.
		trials := []struct {
			block          string
			x, y, z, restX float64
			state          string
			all            bool
		}{
			{"stone", 6.5, 136.5, 8.5, 7.949999999254942, `{Name:"minecraft:stone"}`, true},
			{"stone", 6.5, 136, 8.5, 7.949999999254942, `{Name:"minecraft:stone"}`, false},
			{"stone", 6.5, 137, 8.5, 0, "", false},
			{"stone", 6.5, 136.5, 8, 7.949999999254942, `{Name:"minecraft:stone"}`, false},
			{"stone", 6.5, 136.5, 9, 0, "", false},
			{"stone_slab", 6.5, 136.25, 8.5, 7.949999999254942, `{Properties:{waterlogged:"false",type:"bottom"},Name:"minecraft:stone_slab"}`, true},
			{"stone_slab", 6.5, 136.5, 8.5, 7.949999999254942, `{Properties:{waterlogged:"false",type:"bottom"},Name:"minecraft:stone_slab"}`, true},
			{"stone_slab", 6.5, 136.75, 8.5, 0, "", false},
			{"stone_slab[type=top]", 6.5, 136.25, 8.5, 0, "", false},
			{"stone_slab[type=top]", 6.5, 136.5, 8.5, 7.949999999254942, `{Properties:{waterlogged:"false",type:"top"},Name:"minecraft:stone_slab"}`, false},
			{"oak_fence", 6.5, 136.75, 8.5, 8.324999999254942, `{Properties:{east:"false",waterlogged:"false",south:"false",north:"false",west:"false"},Name:"minecraft:oak_fence"}`, false},
			{"oak_fence", 6.5, 136.75, 8.2, 0, "", true},
			{"oak_fence", 6.5, 137.25, 8.5, 0, "", false},
			{"iron_bars", 6.5, 136.75, 8.5, 8.387499999254942, `{Properties:{east:"false",waterlogged:"false",south:"false",north:"false",west:"false"},Name:"minecraft:iron_bars"}`, false},
			{"iron_bars", 6.5, 136.75, 8.1, 0, "", false},
			{"oak_fence_gate[facing=east,open=false]", 6.5, 136.75, 8.5, 8.324999999254942, `{Properties:{in_wall:"false",powered:"false",facing:"east",open:"false"},Name:"minecraft:oak_fence_gate"}`, false},
			{"oak_fence_gate[facing=east,open=true]", 6.5, 136.75, 8.5, 0, "", false},
			{"cobblestone_wall", 6.5, 136.75, 8.5, 8.199999999254942, `{Properties:{east:"none",waterlogged:"false",south:"none",north:"none",west:"none",up:"true"},Name:"minecraft:cobblestone_wall"}`, false},
			{"cobblestone_wall", 6.5, 136.75, 8.2, 0, "", false},
			{"chest", 6.5, 136.75, 8.5, 8.012499999254942, `{Properties:{waterlogged:"false",facing:"north",type:"single"},Name:"minecraft:chest"}`, true},
			{"chest", 6.5, 136.9, 8.5, 0, "", false},
			{"cauldron", 6.5, 136.75, 8.5, 7.949999999254942, `{Name:"minecraft:cauldron"}`, false},
			{"glass_pane", 6.5, 136.75, 8.25, 0, "", false},
			{"glass_pane", 6.5, 136.75, 8.5, 8.387499999254942, `{Properties:{east:"false",waterlogged:"false",south:"false",north:"false",west:"false"},Name:"minecraft:glass_pane"}`, false},
			{"soul_sand", 6.5, 136.9, 8.5, 0, "", false},
			{"honey_block", 6.5, 136.5, 8.5, 8.012499999254942, `{Name:"minecraft:honey_block"}`, false},
			{"oak_trapdoor", 6.5, 136.25, 8.5, 0, "", false},
			{"oak_trapdoor", 6.5, 136.125, 8.5, 7.949999999254942, `{Properties:{waterlogged:"false",half:"bottom",powered:"false",facing:"north",open:"false"},Name:"minecraft:oak_trapdoor"}`, false},
			{"oak_sign", 6.5, 136.5, 8.5, 0, "", false},
			{"water", 6.5, 136.5, 8.5, 0, "", false},
			// Start in the target cell. Being inside a solid at the beginning
			// of a tick differs from striking its face during travel.
			{"stone", 8.5, 136.5, 8.5, 8.5, "", true},
			{"stone", 8, 136.5, 8.5, 8.0, "", false},
			{"stone_slab", 8.5, 136.5, 8.5, 0, "", false},
			{"stone_slab[type=top]", 8.5, 136.5, 8.5, 8.5, "", false},
			{"oak_fence", 8.2, 136.5, 8.5, 8.324999999254942, `{Properties:{east:"false",waterlogged:"false",south:"false",north:"false",west:"false"},Name:"minecraft:oak_fence"}`, false},
			{"oak_fence", 8.5, 136.5, 8.5, 8.5, "", true},
			{"oak_fence", 8.375, 136.5, 8.5, 8.375, "", true},
			{"oak_fence", 8.625, 136.5, 8.5, 0, "", false},
			{"iron_bars", 8.2, 136.5, 8.1, 0, "", false},
			{"iron_bars", 8.2, 136.5, 8.5, 8.387499999254942, `{Properties:{east:"false",waterlogged:"false",south:"false",north:"false",west:"false"},Name:"minecraft:iron_bars"}`, false},
			{"oak_fence_gate[facing=east,open=true]", 8.5, 136.5, 8.5, 0, "", false},
			{"oak_fence_gate[facing=east,open=false]", 8.5, 136.5, 8.5, 8.5, "", true},
			{"cauldron", 8.5, 136.625, 8.5, 8.824999999254942, `{Name:"minecraft:cauldron"}`, false},
			{"cauldron", 8.5, 136.1, 8.5, 0, "", false},
			{"chest", 8.5, 136.875, 8.5, 0, "", false},
		}
		for _, kind := range []string{"arrow", "trident", "spectral_arrow"} {
			for i, l := range trials {
				if kind != "arrow" && !l.all {
					continue
				}
				label := fmt.Sprintf("%s trial %d %s", kind, i, l.block)
				c.command("setblock 8 136 8 "+l.block, "commands.setblock.success")
				pos, v := [3]float64{l.x, l.y, l.z}, [3]float64{4, 0, 0}
				check := fireTestArrow(t, c, label, kind, pos, v, "")
				var state any
				var want []string
				if l.restX != 0 {
					want = []string{"M00", "D0a0801ff"}
				}
				if l.state != "" {
					r := snbtReader{s: l.state}
					state = r.value()
					if r.truncated {
						t.Fatalf("bad expected state %q", l.state)
					}
				}
				for tick := 1; tick <= 2; tick++ {
					c.advance(1)
					m := readTestArrow(t, c)
					ground, shake := 0., 0.
					if l.restX != 0 {
						pos[0], v = l.restX, [3]float64{}
						ground = 1
						if state != nil {
							shake = float64(8 - tick)
						}
					} else {
						for j := range v {
							pos[j] += v[j]
							v[j] *= float64(float32(.99))
						}
						v[1] -= .05
					}
					checkArrowTravel(t, label, tick, m, pos, v)
					if m["inGround"] != ground || m["shake"] != shake || !reflect.DeepEqual(m["inBlockState"], state) {
						t.Fatalf("%s tick %d ground %v shake %v block %v want %v %v %v", label, tick, m["inGround"], m["shake"], m["inBlockState"], ground, shake, state)
					}
					check(tick, want, tick == 2)
				}
				if l.restX != 0 {
					c.command("setblock 8 136 8 air", "commands.setblock.success")
					want = append(want, "D0a0800ff")
					for tick := 3; tick <= 4; tick++ {
						c.advance(1)
						m := readTestArrow(t, c)
						if tick == 4 {
							v[1] = -.05
						}
						checkArrowTravel(t, label, tick, m, pos, v)
						if m["inGround"] != float64(0) {
							t.Fatalf("%s grounded after removal: %v", label, m)
						}
						check(tick, want, tick == 4)
					}
				} else {
					d.command("setblock 8 136 8 air")
				}
				c.observe = nil
				c.command("kill "+edgeArrowSelector, "commands.kill.success.single")
			}
		}
	})
}
func TestArrowImpactFieldsParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("tp @s 8.5 132 8.5", "commands.teleport.success.location.single")
		c := newArrowClock(t, d)
		c.command("setblock 8 136 8 stone", "commands.setblock.success")
		for _, kind := range []string{"arrow", "trident", "spectral_arrow"} {
			check := fireTestArrow(t, c, kind, kind, [3]float64{6.5, 136.5, 8.5}, [3]float64{4, 0, 0}, ",crit:1b,PierceLevel:3b")
			want := []string{"D080001090003ff", "D080001090003ff", "M00", "D0800000900000a0801ff"}
			for tick := 1; tick <= 2; tick++ {
				c.advance(1)
				m := readTestArrow(t, c)
				if m["crit"] != float64(0) || m["PierceLevel"] != float64(0) || m["inGround"] != float64(1) {
					t.Fatalf("%s tick %d hit fields %v", kind, tick, m)
				}
				check(tick, want, tick == 2)
			}
			c.observe = nil
			c.command("kill "+edgeArrowSelector, "commands.kill.success.single")
		}
	})
}
