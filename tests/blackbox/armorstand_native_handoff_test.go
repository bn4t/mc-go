//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// Exchange two stands with different gravity-independent shapes. Edit
// the first, clear the second and write a third in the middle server.
func TestArmorStandNativeHandoff(t *testing.T) {
	id := func(i int) string { return fmt.Sprintf("[I;54,37,91,%d]", i) }
	sel := func(i int) string { return fmt.Sprintf("@e[tag=Joint%d,limit=1]", i) }
	add := func(c *combatClock, i int) {
		fields := []string{
			"Small:1b,ShowArms:1b,NoBasePlate:1b,DisabledSlots:7,Pose:{Head:[450.25f,-181f,5f],LeftArm:[-10f,0f,-10f],RightLeg:[10f,11f,12f]}",
			"Marker:1b,Invisible:1b,Pose:{RightArm:[0f,0f,0f],LeftLeg:[4f,-3f,2f]}",
			"NoBasePlate:1b,Invisible:1b,Pose:{Head:[12.5f,0f,0f],Body:[210,-15,40],LeftArm:[5f,6f,7f]}",
		}
		c.command(fmt.Sprintf("summon armor_stand %d -59 6 {Tags:[Joint%d],UUID:%s,NoGravity:1b,%s}", 4+3*i, i, id(i), fields[i]), "commands.summon.success")
	}
	angles := func(x, y, z float32) nbt.List { return nbt.List{Elem: nbt.TagFloat, Items: []any{x, y, z}} }
	type state struct {
		pose                                map[string]any
		noBase, arms, small, hidden, marker int8
		mask                                int32
	}
	expected := func(i int, edited bool) state {
		switch {
		case i == 2:
			return state{pose: map[string]any{"Head": angles(12.5, 0, 0), "Body": angles(210, -15, 40), "LeftArm": angles(5, 6, 7)}, noBase: 1, hidden: 1}
		case i == 1 && edited:
			return state{pose: map[string]any{}}
		case i == 1:
			return state{pose: map[string]any{"RightArm": angles(0, 0, 0), "LeftLeg": angles(4, -3, 2)}, hidden: 1, marker: 1}
		case edited:
			return state{pose: map[string]any{"RightArm": angles(-45, 190, 2), "RightLeg": angles(10, 11, 12)}, arms: 1, mask: 19}
		default:
			return state{pose: map[string]any{"Head": angles(90.25, -181, 5), "RightLeg": angles(10, 11, 12)}, arms: 1, small: 1, noBase: 1, mask: 7}
		}
	}
	live := func(c *combatClock, i int, edited bool) {
		t.Helper()
		want := expected(i, edited)
		get := "data get entity " + sel(i) + " "
		relData(t, c, get+"UUID", id(i))
		relData(t, c, get+"NoBasePlate", fmt.Sprintf("%db", want.noBase))
		relData(t, c, get+"DisabledSlots", fmt.Sprint(want.mask))
		for _, limb := range []string{"Head", "Body", "LeftArm", "RightArm", "LeftLeg", "RightLeg"} {
			cmd := get + "Pose." + limb
			if v, ok := want.pose[limb].(nbt.List); ok {
				text := "["
				for j, x := range v.Items {
					if j != 0 {
						text += ", "
					}
					f := x.(float32)
					if f == float32(int(f)) {
						text += fmt.Sprintf("%.1ff", f)
					} else {
						text += fmt.Sprintf("%gf", f)
					}
				}
				relData(t, c, cmd, text+"]")
			} else {
				relReplies(t, c, cmd, "arguments.nbtpath.nothing_found")
			}
		}
	}
	check := func(n int, path string) {
		t.Helper()
		columns, err := world.LoadEntityRegionChunks(world.DimensionDir(path, "minecraft:overworld"))
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < min(n+2, 3); i++ {
			count := 0
			want := expected(i, n > 0)
			for pos, rows := range columns {
				for _, m := range rows {
					if !reflect.DeepEqual(m["UUID"], []int32{54, 37, 91, int32(i)}) {
						continue
					}
					count++
					if pos != ([2]int32{}) || m["id"] != "minecraft:armor_stand" {
						t.Fatalf("pass %d stand %d in %v as %v", n, i, pos, m["id"])
					}
					fields := map[string]any{"NoGravity": int8(1), "Pose": want.pose, "NoBasePlate": want.noBase, "ShowArms": want.arms, "Small": want.small, "Invisible": want.hidden, "DisabledSlots": want.mask}
					if want.marker != 0 {
						fields["Marker"] = want.marker
					} else if _, ok := m["Marker"]; ok {
						t.Fatalf("pass %d stand %d retained Marker", n, i)
					}
					for key, value := range fields {
						if !reflect.DeepEqual(m[key], value) {
							t.Fatalf("pass %d stand %d %s=%#v want %#v", n, i, key, m[key], value)
						}
					}
					for _, key := range []string{"CanPickUpLoot", "LeftHanded", "PersistenceRequired", "NoAI"} {
						if _, ok := m[key]; ok {
							t.Fatalf("unexpected stand field %s=%v", key, m[key])
						}
					}
				}
			}
			if count != 1 {
				t.Fatalf("pass %d stand %d found %d times", n, i, count)
			}
		}
	}
	pass := func(n int) playerFilePassBB {
		return playerFilePassBB{
			play: func(c *combatClock) {
				if n == 0 {
					c.command("gamerule minecraft:respawn_radius 0", "commands.gamerule.set")
					c.command("setworldspawn 8 -60 8", "commands.setworldspawn.success")
					add(c, 0)
					add(c, 1)
				}
				live(c, 0, n == 2)
				live(c, 1, n == 2)
				if n == 1 {
					c.command("data merge entity "+sel(0)+" {Small:0b,NoBasePlate:0b,DisabledSlots:19,Pose:{Head:[0f,0f,0f],RightArm:[-45f,550f,2f]}}", "commands.data.entity.modified")
					c.command("data modify entity "+sel(1)+" Pose set value {}", "commands.data.entity.modified")
					c.command("data merge entity "+sel(1)+" {Marker:0b,Invisible:0b}", "commands.data.entity.modified")
					live(c, 0, true)
					live(c, 1, true)
					add(c, 2)
				}
				if n > 0 {
					live(c, 2, true)
				}
			},
			saved: func(path string) { check(n, path) },
		}
	}
	exchangePlayerFileBB(t, "PoseKeeper", [3]playerFilePassBB{pass(0), pass(1), pass(2)})
}
