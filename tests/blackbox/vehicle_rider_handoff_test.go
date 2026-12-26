//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// Keep a storage vehicle below a living root. Both the cargo and the
// vehicle's rider have to survive as part of the same on-disk record.
func TestVehicleRiderNativeHandoff(t *testing.T) {
	const actor = "CartKeeper"
	uid := func(k, n int) string { return fmt.Sprintf("[I;87,23,%d,%d]", k, n) }
	root := func(k int) string { return fmt.Sprintf("@e[tag=Crew%d,limit=1]", k) }
	summon := func(d *combatClock, k int) {
		cmd := fmt.Sprintf("summon cow %d -60 6 {UUID:%s,Tags:[Crew%d],NoGravity:1b,NoAI:1b,PersistenceRequired:1b,Passengers:[{id:chest_minecart,NoGravity:1b,Silent:1b,UUID:%s,Items:[{Slot:4b,id:emerald,count:7}],Passengers:[{id:sheep,UUID:%s,Color:6b,NoAI:1b,NoGravity:1b,PersistenceRequired:1b}]}]}", 5+4*k, uid(k, 0), k, uid(k, 1), uid(k, 2))
		d.command(cmd, "commands.summon.success")
	}
	values := func(edited bool) (int32, int8) {
		if edited {
			return 11, 12
		}
		return 7, 6
	}
	live := func(d *combatClock, k int, edited bool) {
		t.Helper()
		count, color := values(edited)
		path := "execute as " + root(k) + " on passengers "
		relData(t, d, path+"run data get entity @s UUID", uid(k, 1))
		relData(t, d, path+"on passengers run data get entity @s UUID", uid(k, 2))
		relData(t, d, path+"on passengers on vehicle on vehicle run data get entity @s UUID", uid(k, 0))
		get := "data get entity " + root(k) + " Passengers[0]."
		relData(t, d, get+"Items[0].Slot", "4b")
		relData(t, d, get+"Items[0].id", `"minecraft:emerald"`)
		relData(t, d, get+"Items[0].count", fmt.Sprint(count))
		relData(t, d, get+"Passengers[0].Color", fmt.Sprintf("%db", color))
	}
	check := func(pass int, path string) {
		t.Helper()
		cols, err := world.LoadEntityRegionChunks(world.DimensionDir(path, "minecraft:overworld"))
		if err != nil {
			t.Fatal(err)
		}
		only := func(m map[string]any, key string) map[string]any {
			t.Helper()
			v, ok := m[key].(nbt.List)
			if !ok || v.Elem != nbt.TagCompound || len(v.Items) != 1 {
				t.Fatalf("pass %d %s.%s %v", pass, m["id"], key, m[key])
			}
			return v.Items[0].(map[string]any)
		}
		for k := 0; k <= min(1, pass); k++ {
			ids := func(n int) []int32 { return []int32{87, 23, int32(k), int32(n)} }
			found := 0
			for pos, rows := range cols {
				for _, m := range rows {
					if reflect.DeepEqual(m["UUID"], ids(1)) || reflect.DeepEqual(m["UUID"], ids(2)) {
						t.Fatalf("pass %d stray rider in %v", pass, pos)
					}
					if !reflect.DeepEqual(m["UUID"], ids(0)) {
						continue
					}
					found++
					if pos != ([2]int32{}) || m["id"] != "minecraft:cow" {
						t.Fatalf("pass %d root %v in %v", pass, m["id"], pos)
					}
					cart := only(m, "Passengers")
					if cart["id"] != "minecraft:chest_minecart" || !reflect.DeepEqual(cart["UUID"], ids(1)) || cart["Silent"] != int8(1) {
						t.Fatalf("pass %d cart %v", pass, cart)
					}
					count, color := values(k == 0 && pass > 0)
					item, sheep := only(cart, "Items"), only(cart, "Passengers")
					if item["Slot"] != int8(4) || item["id"] != "minecraft:emerald" || item["count"] != count {
						t.Fatalf("pass %d cargo %v", pass, item)
					}
					if sheep["id"] != "minecraft:sheep" || !reflect.DeepEqual(sheep["UUID"], ids(2)) || sheep["Color"] != color {
						t.Fatalf("pass %d sheep %v", pass, sheep)
					}
				}
			}
			if found != 1 {
				t.Fatalf("pass %d group %d found %d times", pass, k, found)
			}
		}
	}
	pass := func(i int) playerFilePassBB {
		return playerFilePassBB{play: func(d *combatClock) {
			if i == 0 {
				d.command("gamerule minecraft:respawn_radius 0", "commands.gamerule.set")
				d.command("setworldspawn 8 -60 8", "commands.setworldspawn.success")
				summon(d, 0)
			}
			live(d, 0, i == 2)
			if i == 1 {
				prefix := "execute as " + root(0) + " on passengers "
				relReplies(t, d, prefix+"run data modify entity @s Items[0].count set value 11", "commands.data.entity.modified")
				relReplies(t, d, prefix+"on passengers run data merge entity @s {Color:12b}", "commands.data.entity.modified")
				live(d, 0, true)
				summon(d, 1)
			}
			if i != 0 {
				live(d, 1, false)
			}
		}, saved: func(path string) { check(i, path) }}
	}
	exchangePlayerFileBB(t, actor, [3]playerFilePassBB{pass(0), pass(1), pass(2)})
}
