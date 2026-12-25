package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func withMobFrostBB(t *testing.T, run func(c *combatClock)) {
	t.Helper()
	targets := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("ColdClock")}, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 4 })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			c := &combatClock{t: t, peer: openChatTestPeer(t, host.addr, "ColdClock")}
			c.freezeAt(4, .5, -50, 15.5, map[[2]int32]bool{{-1, 0}: true, {0, 0}: true, {-1, 1}: true, {0, 1}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("difficulty normal", "")
			c.command("time set midnight", "commands.time.set.time_marker")
			c.command("scoreboard objectives add IceClock minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			c.waitForEntityTicks([2]int32{-1, 0}, [2]int32{0, 0}, [2]int32{-1, 1}, [2]int32{0, 1})
			run(c)
		})
	}
}

func frostTargetBB(i int) string { return fmt.Sprintf("@e[tag=cold%d,limit=1]", i) }
func frostSnapshotBB(c *combatClock, i int, want int32) map[string]any {
	c.t.Helper()
	a := c.command("data get entity "+frostTargetBB(i), "commands.data.entity.query")
	if len(a) != 2 {
		c.t.Fatalf("subject %d data %v", i, a)
	}
	r := snbtReader{s: mobKBComponentTextBB(a[1])}
	m, _ := r.value().(map[string]any)
	var value any
	if want > 0 {
		value = float64(want)
	}
	if r.truncated || m["TicksFrozen"] != value || m["NoAI"] != float64(1) {
		c.t.Fatalf("subject %d world age %d freeze %v want %v NoAI %v", i, c.age, m["TicksFrozen"], value, m["NoAI"])
	}
	return m
}

// The save projection omits every non-positive count. The actual
// signed value still travels on metadata 7 and can affect later steps.
func TestMobFreezeFieldsParity(t *testing.T) {
	withMobFrostBB(t, func(c *combatClock) {
		t := c.t
		inputs := []string{"", "-1", "0", "1", "-2", "127b", "32767s", "5.75f", "-1.25d", "2147483648L", "-2147483651L", "2147483649.25d", "\"7\"", "{}", "1b", "65535", "10", "10", "10", "10", "10", "10", "10", "10"}
		want := []int32{0, -1, 0, 1, -2, 127, 32767, 5, -2, -2147483648, 2147483645, 2147483647, 0, 0, 1, 65535, 10, 10, 10, 10, 10, 10, 10, 10}
		at := map[[3]float64]int{}
		byID := map[int32]int{}
		updates := make([][]int32, len(inputs))
		c.observe = func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlaySpawnEntity:
				a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
				if !ok {
					t.Fatal("short spawn")
				}
				if name, _ := server.EntityTypeName(a.typ); name != "cow" {
					return
				}
				pos := [3]float64{a.x, a.y, a.z}
				i, ok := at[pos]
				if !ok {
					t.Fatalf("unexpected cow %d %v", a.eid, pos)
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
				if e, ok := decodeMetaEntries(t, b)[7]; ok {
					vr := protocol.NewPacketReader(e.val)
					n, err := vr.VarInt()
					if err != nil || e.typ != 1 || vr.Remaining() != 0 {
						t.Fatalf("cow %d metadata %+v", i, e)
					}
					updates[i] = append(updates[i], n)
				}
			}
		}
		pos := func(i int) (int, int) { return -12 + i%6*5, 4 + i/6*7 }
		for i, raw := range inputs {
			if raw != "" {
				raw = ",TicksFrozen:" + raw
			}
			x, z := pos(i)
			at[[3]float64{float64(x) + .5, -60, float64(z) + .5}] = i
			c.command(fmt.Sprintf(`summon cow %.1f -60 %.1f {Tags:["cold%d"],NoAI:1b,NoGravity:1b,PersistenceRequired:1b%s}`, float64(x)+.5, float64(z)+.5, i, raw), "commands.summon.success")
		}
		check := func(before []int32) {
			t.Helper()
			c.waitPlayerFrames("IceClock", 3)
			for i, n := range want {
				frostSnapshotBB(c, i, n)
				var values []int32
				if before == nil {
					if n != 0 {
						values = []int32{n, n}
					}
				} else if before[i] != n {
					values = []int32{n}
				}
				if !slices.Equal(updates[i], values) {
					t.Fatalf("cow %d age %d updates %v want %v", i, c.age, updates[i], values)
				}
				updates[i] = nil
			}
		}
		check(nil)
		if len(at) != 0 || len(byID) != len(inputs) {
			t.Fatalf("incomplete pairing %v %v", at, byID)
		}
		for i, edit := range []string{"TicksFrozen:-1", "", "TicksFrozen:\"7\"", "TicksFrozen:249", "TicksFrozen:5.4f", "Silent:1b", "TicksFrozen:3b", "TicksFrozen:0"} {
			sel := frostTargetBB(16 + i)
			if edit == "" {
				c.command("data remove entity "+sel+" TicksFrozen", "commands.data.entity.modified")
			} else {
				c.command("data merge entity "+sel+" {"+edit+"}", "commands.data.entity.modified")
			}
		}
		before := slices.Clone(want)
		copy(want[16:], []int32{-1, 0, 0, 249, 5, 10, 3, 0})
		check(before)
		for i := 0; i < 12; i++ {
			x, z := pos(i)
			c.command(fmt.Sprintf("setblock %d -60 %d powder_snow", x, z), "commands.setblock.success")
		}
		for _, next := range [][]int32{
			{1, 0, 1, 2, -1, 128, 140, 6, -1, -2147483647, 140, -2147483648, 0, 0, 0, 65533, 0, 0, 0, 247, 3, 8, 1, 0},
			{2, 1, 2, 3, 0, 129, 140, 7, 0, -2147483646, 140, -2147483647, 0, 0, 0, 65531, 0, 0, 0, 245, 1, 6, 0, 0},
			{3, 2, 3, 4, 1, 130, 140, 8, 1, -2147483645, 140, -2147483646, 0, 0, 0, 65529, 0, 0, 0, 243, 0, 4, 0, 0},
		} {
			c.advance(1)
			before, want = want, next
			check(before)
		}
	})
}

// Cover the four player armor slots and body separately from hands,
// saddle and an untagged armor item. A skeleton has its own veto.
func TestMobFreezeDamageParity(t *testing.T) {
	withMobFrostBB(t, func(c *combatClock) {
		t := c.t
		type exposure struct {
			kind, slot, item string
			hp, damage       int
		}
		cases := []exposure{
			{"cow", "", "", 10, 1},
			{"cow", "feet", "leather_boots", 10, 0},
			{"cow", "chest", "leather_chestplate", 10, 0},
			{"cow", "head", "leather_helmet", 10, 0},
			{"cow", "legs", "leather_leggings", 10, 0},
			{"cow", "head", "leather_horse_armor", 10, 0},
			{"cow", "body", "leather_horse_armor", 10, 0},
			{"cow", "saddle", "leather_boots", 10, 1},
			{"cow", "feet", "iron_boots", 10, 1},
			{"cow", "mainhand", "leather_boots", 10, 1},
			{"cow", "offhand", "leather_helmet", 10, 1},
			{"horse", "body", "leather_horse_armor", 53, 0},
			{"blaze", "", "", 20, 5},
			{"strider", "", "", 20, 5},
			{"polar_bear", "", "", 30, 0},
			{"bogged", "", "", 16, 1},
			{"skeleton", "", "", 20, 0},
			{"wither_skeleton", "", "", 20, 1},
			{"parched", "", "", 16, 1},
			{"stray", "", "", 20, 0},
		}
		for i, v := range cases {
			x, z := -12+i%4*8, 4+i/4*6
			c.command(fmt.Sprintf("fill %d -61 %d %d -57 %d stone hollow", x-2, z-2, x+2, z+2), "commands.fill.success")
			c.command(fmt.Sprintf("fill %d -60 %d %d -59 %d powder_snow", x-1, z-1, x+1, z+1), "commands.fill.success")
			gear := ""
			if v.slot != "" {
				gear = fmt.Sprintf(`,equipment:{%s:{id:"minecraft:%s",count:1}}`, v.slot, v.item)
			}
			c.command(fmt.Sprintf(`summon %s %.1f -60 %.1f {Tags:["cold%d"],NoAI:1b,NoGravity:1b,PersistenceRequired:1b,TicksFrozen:139%s}`, v.kind, float64(x)+.5, float64(z)+.5, i, gear), "commands.summon.success")
		}
		start := c.age
		for _, n := range []int{0, 1, 2, 39, 40, 41, 79, 80, 81} {
			if n != 0 {
				c.advance(start + int64(n) - c.age)
			}
			if n == 0 || n == 39 || n == 79 {
				c.waitPlayerFrames("IceClock", 5)
			}
			for i, v := range cases {
				count := min(140, 139+n)
				if v.damage == 0 {
					count = max(0, 139-2*n)
				}
				m := frostSnapshotBB(c, i, int32(count))
				if m["Health"] != float64(v.hp-v.damage*(n/40)) {
					t.Fatalf("step %d case %d %+v health %v", n, i, v, m["Health"])
				}
				if v.item != "" {
					gear, _ := m["equipment"].(map[string]any)
					item, _ := gear[v.slot].(map[string]any)
					if item["id"] != "minecraft:"+v.item || item["count"] != float64(1) {
						t.Fatalf("case %d step %d wrong gear %v", i, n, gear)
					}
				}
			}
		}
	})
}

func TestMobFreezeThawParity(t *testing.T) {
	withMobFrostBB(t, func(c *combatClock) {
		cells := func(i int, block string) {
			x, z := -12+i%4*8, 6+i/4*9
			c.command(fmt.Sprintf("fill %d -60 %d %d -59 %d %s", x-1, z-1, x+1, z+1, block), "commands.fill.success")
		}
		for i, kind := range []string{"skeleton", "cow", "stray"} {
			x := -12 + i*8
			c.command(fmt.Sprintf("fill %d -61 4 %d -57 8 stone hollow", x-2, x+2), "commands.fill.success")
			cells(i, "powder_snow")
			c.command(fmt.Sprintf(`summon %s %.1f -60 6.5 {Tags:["cold%d"],NoAI:1b,NoGravity:1b,PersistenceRequired:1b,TicksFrozen:9}`, kind, float64(x)+.5, i), "commands.summon.success")
		}
		for n := 0; n <= 12; n++ {
			if n > 0 {
				c.advance(1)
			}
			for i := 0; i < 3; i++ {
				count := max(0, 9-2*n)
				if i == 1 {
					count = 9 + min(n, 5) - 2*max(0, n-5)
				}
				frostSnapshotBB(c, i, int32(count))
			}
			if n == 5 {
				for i := 0; i < 3; i++ {
					cells(i, "air")
				}
			}
		}
	})
}
