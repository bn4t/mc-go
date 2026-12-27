//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
)

// The selected stack lives in Inventory. Its presence also affects
// whether the empty equipment compound exists in the native file.
func TestHeldEquipmentHandoff(t *testing.T) {
	const name = "HandGear"
	type stack struct {
		id string
		n  int32
	}
	live := func(c *combatClock, want stack) {
		t.Helper()
		if want.n == 0 {
			c.command("data get entity @s equipment", "arguments.nbtpath.nothing_found")
			c.command("data get entity @s SelectedItem", "arguments.nbtpath.nothing_found")
			return
		}
		for _, field := range []struct{ path, value string }{
			{"equipment", "{}"}, {"SelectedItem.id", fmt.Sprintf("%q", "minecraft:"+want.id)}, {"SelectedItem.count", fmt.Sprint(want.n)},
		} {
			got := c.command("data get entity @s "+field.path, "commands.data.entity.query")
			if len(got) != 2 || mobKBComponentTextBB(got[1]) != field.value {
				t.Fatalf("%s got %v want %s", field.path, got, field.value)
			}
		}
	}
	pass := func(before, after stack) playerFilePassBB {
		return playerFilePassBB{
			play: func(c *combatClock) {
				live(c, before)
				arg := "air"
				if after.n > 0 {
					arg = fmt.Sprintf("%s %d", after.id, after.n)
				}
				c.command("item replace entity @s weapon.mainhand with "+arg, "commands.item.entity.set.success.single")
				live(c, after)
			},
			saved: func(world string) {
				t.Helper()
				v := readPlayerSaveNBT(t, world, name)
				if _, dup := v["SelectedItem"]; dup || v["SelectedItemSlot"] != int32(0) {
					t.Fatalf("stored selection %v duplicate %t", v["SelectedItemSlot"], dup)
				}
				gear, present := v["equipment"]
				if present != (after.n > 0) || present && !reflect.DeepEqual(gear, map[string]any{}) {
					t.Fatalf("equipment %#v want empty compound present=%t", gear, after.n > 0)
				}
				inv, ok := v["Inventory"].(nbt.List)
				if !ok {
					t.Fatal("missing inventory")
				}
				if after.n == 0 {
					if inv.Elem != 0 || len(inv.Items) != 0 {
						t.Fatalf("failed clear %#v", inv)
					}
					return
				}
				want := nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"Slot": int8(0), "id": "minecraft:" + after.id, "count": after.n}}}
				if !reflect.DeepEqual(inv, want) {
					t.Fatalf("got %#v want %#v", inv, want)
				}
			},
		}
	}
	first, second := stack{"stone", 3}, stack{"stick", 2}
	exchangePlayerFileBB(t, name, [3]playerFilePassBB{pass(stack{}, first), pass(first, second), pass(second, stack{})})
}
