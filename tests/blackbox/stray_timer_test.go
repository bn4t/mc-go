package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func withStrayTimerBB(t *testing.T, check func(*combatClock)) {
	t.Helper()
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Snow")}, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 4 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			c := &combatClock{t: t, peer: openChatTestPeer(t, host.addr, "Snow")}
			c.freezeAt(4, .5, -50, 15.5, map[[2]int32]bool{{-1, 0}: true, {0, 0}: true, {-1, 1}: true, {0, 1}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("difficulty normal", "")
			c.command("time set midnight", "commands.time.set.time_marker")
			c.waitForEntityTicks([2]int32{-1, 0}, [2]int32{0, 0}, [2]int32{-1, 1}, [2]int32{0, 1})
			check(c)
		})
	}
}

func snowTargetBB(i int) string { return fmt.Sprintf("@e[type=skeleton,tag=snow%d,limit=1]", i) }
func checkStrayTimerBB(c *combatClock, i int, want int32) {
	c.t.Helper()
	a := c.command("data get entity "+snowTargetBB(i), "commands.data.entity.query")
	if len(a) != 2 {
		c.t.Fatalf("skeleton %d data %v", i, a)
	}
	r := snbtReader{s: mobKBComponentTextBB(a[1])}
	m, _ := r.value().(map[string]any)
	if r.truncated || m["StrayConversionTime"] != float64(want) {
		c.t.Fatalf("skeleton %d at world tick %d has timer %v, want %d", i, c.age, m["StrayConversionTime"], want)
	}
}

// Use tags for all command reads and the spawn coordinates to identify
// each metadata stream. Index 16 is a boolean, not a timer update.
func TestStrayTimerParity(t *testing.T) {
	withStrayTimerBB(t, func(c *combatClock) {
		t := c.t
		c.command("scoreboard objectives add SnowClock minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		raw := []string{"", "-1", "0", "1", "-2", "127b", "32767s", "5.75f", "-1.25d", "2147483648L", "-2147483651L", "2147483649.25d", "\"7\"", "{}", "1b", "65535", "10", "10", "10", "10", "10", "10", "10", "10"}
		want := []int32{-1, -1, 0, 1, -2, 127, 32767, 5, -2, -2147483648, 2147483645, 2147483647, -1, -1, 1, 65535, 10, 10, 10, 10, 10, 10, 10, 10}
		var flags [24][]byte
		byID := map[int32]int{}
		at := map[[3]float64]int{}
		c.observe = func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlaySpawnEntity:
				a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
				if !ok {
					t.Fatal("bad spawn")
				}
				if kind, _ := server.EntityTypeName(a.typ); kind != "skeleton" {
					return
				}
				pos := [3]float64{a.x, a.y, a.z}
				i, ok := at[pos]
				if !ok {
					t.Fatalf("unexpected skeleton %d at %v", a.eid, pos)
				}
				byID[a.eid] = i
				delete(at, pos)
			case server.IDPlayEntityMetadata:
				r := protocol.NewPacketReader(p.Data)
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				i, ok := byID[id]
				if !ok {
					return
				}
				b, err := r.Read(r.Remaining())
				if err != nil {
					t.Fatal(err)
				}
				if e, ok := decodeMetaEntries(t, b)[16]; ok {
					if e.typ != 8 || len(e.val) != 1 || e.val[0] > 1 {
						t.Fatalf("skeleton %d invalid flag %+v", i, e)
					}
					flags[i] = append(flags[i], e.val[0])
				}
			}
		}
		for i, v := range raw {
			if v != "" {
				v = ",StrayConversionTime:" + v
			}
			x, z := float64(-12+i%6*5)+.5, float64(4+i/6*7)+.5
			at[[3]float64{x, -50, z}] = i
			c.command(fmt.Sprintf(`summon skeleton %.1f -50 %.1f {Tags:["snow%d"],NoAI:1b,NoGravity:1b,PersistenceRequired:1b%s}`, x, z, i, v), "commands.summon.success")
			checkStrayTimerBB(c, i, want[i])
		}
		c.advance(1)
		c.waitPlayerFrames("SnowClock", 3)
		for i, w := range want {
			checkStrayTimerBB(c, i, w)
		}
		if len(byID) != len(want) || len(at) != 0 {
			t.Fatalf("spawns %v missing %v", byID, at)
		}
		for i := range flags {
			var initial []byte
			if want[i] != -1 {
				initial = []byte{1, 1}
			}
			if !slices.Equal(flags[i], initial) {
				t.Fatalf("skeleton %d flags %v want %v", i, flags[i], initial)
			}
			flags[i] = nil
		}
		for i, edit := range []string{"StrayConversionTime:-1", "", "StrayConversionTime:\"7\"", "StrayConversionTime:-2", "StrayConversionTime:1.4f", "Silent:1b", "StrayConversionTime:3b", "StrayConversionTime:0"} {
			if edit == "" {
				c.command("data remove entity "+snowTargetBB(i+16)+" StrayConversionTime", "commands.data.entity.modified")
			} else {
				c.command("data merge entity "+snowTargetBB(i+16)+" {"+edit+"}", "commands.data.entity.modified")
			}
		}
		copy(want[16:], []int32{-1, -1, -1, -2, 1, 10, 3, 0})
		c.advance(1)
		c.waitPlayerFrames("SnowClock", 3)
		for i, w := range want {
			checkStrayTimerBB(c, i, w)
		}
		for i := 0; i < 7; i++ {
			c.command("data merge entity "+snowTargetBB(i)+" {NoAI:0b}", "commands.data.entity.modified")
		}
		c.advance(1)
		c.waitPlayerFrames("SnowClock", 3)
		for i := 0; i < 7; i++ {
			checkStrayTimerBB(c, i, -1)
		}
		for i, f := range flags {
			var updates []byte
			if i >= 2 && i < 7 || i >= 16 && i < 19 {
				updates = []byte{0}
			}
			if !slices.Equal(f, updates) {
				t.Fatalf("skeleton %d changes %v want %v", i, f, updates)
			}
		}
	})
}

// Skeleton.tick consumes the last inside-block pass. The first contact,
// final contact and the 140-count threshold are separate observations.
func TestStrayContactParity(t *testing.T) {
	withStrayTimerBB(t, func(c *combatClock) {
		t := c.t
		start := c.age
		positions := func(i int) (int, int) { return -12 + i%4*8, 6 + i/4*9 }
		cells := func(i int, block string) {
			x, z := positions(i)
			c.command(fmt.Sprintf("fill %d -60 %d %d -59 %d %s", x-1, z-1, x+1, z+1, block), "commands.fill.success")
		}
		merge := func(i int, f string) {
			c.command("data merge entity "+snowTargetBB(i)+" {"+f+"}", "commands.data.entity.modified")
		}
		old := make(map[int32]int)
		replaced := map[int]int{}
		var retired []int
		c.observe = func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlaySpawnEntity:
				a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
				if !ok {
					t.Fatal("short add")
				}
				name, _ := server.EntityTypeName(a.typ)
				if name != "skeleton" && name != "stray" {
					return
				}
				for i := 0; i < 8; i++ {
					x, z := positions(i)
					if a.x >= float64(x-1) && a.x <= float64(x+2) && a.z >= float64(z-1) && a.z <= float64(z+2) {
						if name == "skeleton" {
							old[a.eid] = i
						} else {
							if c.age-start != 15 {
								t.Fatalf("stray in cell %d on step %d", i, c.age-start)
							}
							replaced[i]++
						}
						return
					}
				}
				t.Fatalf("%s outside cells at %v,%v", name, a.x, a.z)
			case server.IDPlayRemoveEntity:
				r := protocol.NewPacketReader(p.Data)
				n, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				for range n {
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if i, ok := old[id]; ok {
						if c.age-start != 15 || replaced[i] != 1 {
							t.Fatalf("removed %d at step %d before replacement %v", i, c.age-start, replaced)
						}
						retired = append(retired, i)
					}
				}
			}
		}
		for i, flags := range []string{"", ",StrayConversionTime:10", ",NoAI:1b,StrayConversionTime:10", "", "", ",NoAI:1b,StrayConversionTime:10", ",StrayConversionTime:10", ",NoAI:1b"} {
			x, z := positions(i)
			c.command(fmt.Sprintf("fill %d -61 %d %d -57 %d stone hollow", x-2, z-2, x+2, z+2), "commands.fill.success")
			cells(i, "powder_snow")
			c.command(fmt.Sprintf(`summon skeleton %.1f -60 %.1f {Tags:["snow%d"],NoGravity:1b,Invulnerable:1b,PersistenceRequired:1b%s}`, float64(x)+.5, float64(z)+.5, i, flags), "commands.summon.success")
		}
		const converted int32 = -2 // Expected type change in these nonnegative countdown cases.
		check := func(step int64, want [8]int32) {
			t.Helper()
			if n := step - (c.age - start); n > 0 {
				c.advance(n)
			}
			for i, w := range want {
				if w == converted {
					c.command("execute if entity "+snowTargetBB(i), "commands.execute.conditional.fail")
					c.command(fmt.Sprintf("execute if entity @e[type=stray,tag=snow%d]", i), "commands.execute.conditional.pass_count")
				} else {
					checkStrayTimerBB(c, i, w)
				}
			}
		}
		check(0, [8]int32{-1, 10, 10, -1, -1, 10, 10, -1})
		check(1, [8]int32{-1, -1, 10, -1, -1, 10, -1, -1})
		check(4, [8]int32{-1, -1, 10, -1, -1, 10, -1, -1})
		merge(2, "NoAI:0b")
		for _, i := range []int{3, 4, 6} {
			merge(i, "StrayConversionTime:10")
		}
		merge(7, "NoAI:0b,StrayConversionTime:10")
		check(5, [8]int32{-1, -1, 9, 9, 9, 10, 9, 9})
		check(6, [8]int32{-1, -1, 8, 8, 8, 10, 8, 8})
		cells(4, "air")
		merge(6, "StrayConversionTime:-1")
		check(7, [8]int32{-1, -1, 7, 7, 7, 10, -1, 7})
		check(8, [8]int32{-1, -1, 6, 6, -1, 10, -1, 6})
		check(14, [8]int32{-1, -1, 0, 0, -1, 10, -1, 0})
		check(15, [8]int32{-1, -1, converted, converted, -1, 10, -1, converted})
		check(141, [8]int32{-1, -1, converted, converted, -1, 10, -1, converted})
		check(142, [8]int32{300, 300, converted, converted, -1, 10, -1, converted})
		check(143, [8]int32{299, 299, converted, converted, -1, 10, -1, converted})
		slices.Sort(retired)
		if len(old) != 8 || len(replaced) != 3 || !slices.Equal(retired, []int{2, 3, 7}) {
			t.Fatalf("initial %v converted %v retired %v", old, replaced, retired)
		}
	})
}
