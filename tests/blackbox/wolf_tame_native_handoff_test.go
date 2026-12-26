//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Tame one animal on each implementation and read the same UUID,
// owner, applied maximum and current health on the two handoffs.
func TestTamedWolfNativeHandoff(t *testing.T) {
	const actor = "WolfKeeper"
	extra := []string{",Health:2f", ",Health:5f,attributes:[{id:max_health,base:9d,modifiers:[{id:'test:penalty',amount:-4d,operation:'add_value'}]}]"}
	health := []int{40, 36}
	add := func(d *combatClock, i int) {
		t.Helper()
		clock := fmt.Sprintf("tame%d", i)
		d.command("gamemode creative @s", "")
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		d.command("item replace entity @s weapon.mainhand with bone 64", "commands.item.entity.set.success.single")
		d.extra = []int32{server.IDPlayUpdateAttributes}
		var trace wolfTameTrace
		trace.observe(t, d)
		tag := fmt.Sprintf("Pet%d", i)
		relReplies(t, d, fmt.Sprintf("summon wolf %d -60 6 {Tags:[%s],UUID:[I;871,3,2,%d],CollarColor:%db,NoAI:1b,NoGravity:1b,PersistenceRequired:1b%s}", 6+4*i, tag, i, i+4, extra[i]), "commands.summon.success")
		d.waitPlayerFrames(clock, 2)
		modifier := ""
		if i == 1 {
			modifier = "test:penalty"
		}
		trace.tame(t, d, clock, actor, tag, health[i], modifier, health[i]-40)
	}
	check := func(n int, path string) {
		t.Helper()
		columns, err := world.LoadEntityRegionChunks(world.DimensionDir(path, "minecraft:overworld"))
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i <= min(n, 1); i++ {
			count := 0
			for pos, rows := range columns {
				for _, m := range rows {
					if !reflect.DeepEqual(m["UUID"], []int32{871, 3, 2, int32(i)}) {
						continue
					}
					count++
					if pos != ([2]int32{}) || m["id"] != "minecraft:wolf" {
						t.Fatalf("pass %d wolf %d wrong column or type", n, i)
					}
					for key, want := range map[string]any{"Owner": coldMotionUUIDNBT(server.OfflineUUID(actor)), "Health": float32(health[i]), "Sitting": int8(1), "CollarColor": int8(i + 4), "NoAI": int8(1)} {
						if !reflect.DeepEqual(m[key], want) {
							t.Fatalf("pass %d wolf %d %s=%#v want %#v", n, i, key, m[key], want)
						}
					}
					attrs, ok := m["attributes"].(nbt.List)
					if !ok || attrs.Elem != nbt.TagCompound {
						t.Fatal("missing attributes")
					}
					found := 0
					for _, entry := range attrs.Items {
						a := entry.(map[string]any)
						if a["id"] != "minecraft:max_health" {
							continue
						}
						found++
						if a["base"] != float64(40) {
							t.Fatalf("pass %d wolf %d base %#v", n, i, a)
						}
						if i == 1 {
							mods := nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"id": "test:penalty", "operation": "add_value", "amount": float64(-4)}}}
							if !reflect.DeepEqual(a["modifiers"], mods) {
								t.Fatalf("pass %d lost modifier %#v", n, a)
							}
						}
					}
					if found != 1 {
						t.Fatalf("pass %d wolf %d maximum count %d", n, i, found)
					}
				}
			}
			if count != 1 {
				t.Fatalf("pass %d wolf %d count %d", n, i, count)
			}
		}
	}
	pass := func(n int) playerFilePassBB {
		return playerFilePassBB{
			play: func(d *combatClock) {
				if n == 0 {
					d.command("gamerule minecraft:respawn_radius 0", "commands.gamerule.set")
					d.command("setworldspawn 8 -60 8", "commands.setworldspawn.success")
				}
				if n < 2 {
					add(d, n)
				}
				d.advance(3)
				for i := 0; i <= min(n, 1); i++ {
					sel := fmt.Sprintf("@e[tag=Pet%d,limit=1]", i)
					get := "data get entity " + sel + " "
					relData(t, d, get+"Health", fmt.Sprintf("%d.0f", health[i]))
					relData(t, d, get+`attributes[{id:"minecraft:max_health"}].base`, "40.0d")
					relData(t, d, get+"Owner", relPlayerUUID(actor))
					relData(t, d, "execute as "+sel+" on owner run data get entity @s UUID", relPlayerUUID(actor))
				}
			},
			saved: func(path string) { check(n, path) },
		}
	}
	exchangePlayerFileBB(t, actor, [3]playerFilePassBB{pass(0), pass(1), pass(2)})
}
