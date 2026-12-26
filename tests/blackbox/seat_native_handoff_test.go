//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// Keep one tree from vanilla, edit its riders in Go and create another
// tree there. Walk both the live links and the actual entity region.
func TestSeatNativeHandoff(t *testing.T) {
	const actor = "SeatKeeper"
	id := func(tree, part int) string { return fmt.Sprintf("[I;97,13,%d,%d]", tree, part) }
	root := func(tree int) string { return fmt.Sprintf("@e[tag=Group%d,limit=1]", tree) }
	summon := func(c *combatClock, k int) {
		cmd := fmt.Sprintf("summon oak_boat %d -60 6 {UUID:%s,Tags:[Group%d],NoGravity:1b,Passengers:[{id:llama,NoGravity:1b,NoAI:1b,PersistenceRequired:1b,UUID:%s,Strength:4,Variant:3,Tame:1b,ChestedHorse:1b,Temper:11,Passengers:[{id:cat,NoGravity:1b,NoAI:1b,PersistenceRequired:1b,UUID:%s,Owner:%s,Sitting:1b,CollarColor:3b}]},{id:sheep,NoAI:1b,NoGravity:1b,PersistenceRequired:1b,UUID:%s,Color:7b,Sheared:1b}]}", 5+4*k, id(k, 0), k, id(k, 1), id(k, 2), id(k, 1), id(k, 3))
		c.command(cmd, "commands.summon.success")
	}
	want := func(edited bool) (int32, int8, int8) {
		if edited {
			return 21, 10, 4
		}
		return 11, 3, 7
	}
	live := func(c *combatClock, k int, edited bool) {
		t.Helper()
		temp, collar, wool := want(edited)
		prefix := "execute as " + root(k) + " on passengers "
		relData(t, c, prefix+"run data get entity @s UUID", id(k, 1), id(k, 3))
		relData(t, c, prefix+"on vehicle on passengers run data get entity @s UUID", id(k, 1), id(k, 3), id(k, 1), id(k, 3))
		relData(t, c, prefix+"on passengers run data get entity @s UUID", id(k, 2))
		relData(t, c, prefix+"on passengers on owner run data get entity @s UUID", id(k, 1))
		relData(t, c, prefix+"on passengers on vehicle on vehicle run data get entity @s UUID", id(k, 0))
		get := "data get entity " + root(k) + " Passengers"
		relData(t, c, get+"[0].Strength", "4")
		relData(t, c, get+"[0].Temper", fmt.Sprint(temp))
		relData(t, c, get+"[0].Passengers[0].CollarColor", fmt.Sprintf("%db", collar))
		relData(t, c, get+"[1].Color", fmt.Sprintf("%db", wool))
	}
	check := func(pass int, path string) {
		t.Helper()
		columns, err := world.LoadEntityRegionChunks(world.DimensionDir(path, "minecraft:overworld"))
		if err != nil {
			t.Fatal(err)
		}
		ids := func(k, part int) []int32 { return []int32{97, 13, int32(k), int32(part)} }
		verify := func(m map[string]any, k, n int, kind string, fields map[string]any) {
			t.Helper()
			if m["id"] != "minecraft:"+kind || !reflect.DeepEqual(m["UUID"], ids(k, n)) {
				t.Fatalf("pass %d tree %d node %d %v %v", pass, k, n, m["id"], m["UUID"])
			}
			for key, v := range fields {
				if !reflect.DeepEqual(v, m[key]) {
					t.Fatalf("pass %d tree %d %s.%s=%#v want %#v", pass, k, kind, key, m[key], v)
				}
			}
		}
		children := func(m map[string]any, n int) []any {
			p, ok := m["Passengers"].(nbt.List)
			if !ok || p.Elem != nbt.TagCompound || len(p.Items) != n {
				t.Fatalf("pass %d %s passengers %#v", pass, m["id"], m["Passengers"])
			}
			return p.Items
		}
		for k := 0; k <= min(pass, 1); k++ {
			temp, collar, wool := want(k == 0 && pass != 0)
			var count int
			for pos, rows := range columns {
				for _, m := range rows {
					for n := 1; n < 4; n++ {
						if reflect.DeepEqual(m["UUID"], ids(k, n)) {
							t.Fatalf("pass %d orphan %d/%d", pass, k, n)
						}
					}
					if !reflect.DeepEqual(m["UUID"], ids(k, 0)) {
						continue
					}
					if pos != ([2]int32{}) {
						t.Fatalf("unexpected column %v", pos)
					}
					count++
					verify(m, k, 0, "oak_boat", nil)
					pair := children(m, 2)
					llama := pair[0].(map[string]any)
					verify(llama, k, 1, "llama", map[string]any{"Strength": int32(4), "Variant": int32(3), "Temper": temp, "ChestedHorse": int8(1), "Tame": int8(1)})
					verify(children(llama, 1)[0].(map[string]any), k, 2, "cat", map[string]any{"Sitting": int8(1), "CollarColor": collar, "Owner": ids(k, 1)})
					verify(pair[1].(map[string]any), k, 3, "sheep", map[string]any{"Color": wool, "Sheared": int8(1)})
				}
			}
			if count != 1 {
				t.Fatalf("pass %d tree %d count %d", pass, k, count)
			}
		}
	}
	pass := func(i int) playerFilePassBB {
		return playerFilePassBB{
			play: func(c *combatClock) {
				if i == 0 {
					c.command("gamerule minecraft:respawn_radius 0", "commands.gamerule.set")
					c.command("setworldspawn 8 -60 8", "commands.setworldspawn.success")
					summon(c, 0)
				}
				live(c, 0, i == 2)
				if i == 1 {
					for _, change := range []string{
						"on passengers on passengers run data merge entity @s {CollarColor:10b}",
						"on passengers if entity @s[type=llama] run data merge entity @s {Temper:21}",
						"on passengers if entity @s[type=sheep] run data merge entity @s {Color:4b}",
					} {
						relReplies(t, c, "execute as "+root(0)+" "+change, "commands.data.entity.modified")
					}
					live(c, 0, true)
					summon(c, 1)
				}
				if i != 0 {
					live(c, 1, false)
				}
			},
			saved: func(path string) { check(i, path) },
		}
	}
	exchangePlayerFileBB(t, actor, [3]playerFilePassBB{pass(0), pass(1), pass(2)})
}
