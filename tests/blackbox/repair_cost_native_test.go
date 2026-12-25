//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
)

func TestRepairCostNativeHandoff(t *testing.T) {
	const name = "ForgeKeeper"
	type row struct {
		item, patch string
		cost        int32
		noEquipment bool
	}
	type inventory [4]row
	first := inventory{
		{"stone", "[!repair_cost]", -1, false},
		{"diamond_sword", "[repair_cost=2147483647]", 2147483647, false},
		{"saddle", "[!equippable,!repair_cost]", -1, true},
		{"paper", "[repair_cost=0]", 0, false},
	}
	next := inventory{
		{"stone", "[repair_cost=15]", 15, false},
		{"diamond_sword", "[!repair_cost]", -1, false},
		{"saddle", "[repair_cost=1]", 1, false},
		{"paper", "[!repair_cost]", -1, false},
	}
	want := func(rows inventory, disk bool) []any {
		var out []any
		for i, r := range rows {
			st := map[string]any{"id": "minecraft:" + r.item, "count": float64(1), "Slot": float64(i)}
			if disk {
				st["count"] = int32(1)
				st["Slot"] = int8(i)
			}
			comps := map[string]any{}
			if r.cost < 0 {
				comps["!minecraft:repair_cost"] = map[string]any{}
			} else if r.cost != 0 {
				comps["minecraft:repair_cost"] = float64(r.cost)
				if disk {
					comps["minecraft:repair_cost"] = r.cost
				}
			}
			if r.noEquipment {
				comps["!minecraft:equippable"] = map[string]any{}
			}
			if len(comps) > 0 {
				st["components"] = comps
			}
			out = append(out, st)
		}
		return out
	}
	saved := func(rows inventory) func(string) {
		return func(world string) {
			t.Helper()
			inv, ok := readPlayerSaveNBT(t, world, name)["Inventory"].(nbt.List)
			if !ok || inv.Elem != nbt.TagCompound || !reflect.DeepEqual(inv.Items, want(rows, true)) {
				t.Fatalf("inventory in %s: %#v, want %#v", world, inv, want(rows, true))
			}
		}
	}
	check := func(c *combatClock, rows inventory) {
		t.Helper()
		args := c.command("data get entity @s Inventory", "commands.data.entity.query")
		if len(args) != 2 {
			t.Fatalf("query %v", args)
		}
		r := snbtReader{s: mobKBComponentTextBB(args[1])}
		if result := r.value(); r.truncated || !reflect.DeepEqual(result, want(rows, false)) {
			t.Fatalf("inventory %s, want %#v", r.s, want(rows, false))
		}
	}
	replace := func(c *combatClock, rows inventory) {
		t.Helper()
		for i, r := range rows {
			c.command(fmt.Sprintf("item replace entity @s hotbar.%d with %s%s", i, r.item, r.patch), "commands.item.entity.set.success.single")
		}
		check(c, rows)
	}
	exchangePlayerFileBB(t, name, [3]playerFilePassBB{
		{play: func(c *combatClock) { replace(c, first) }, saved: saved(first)},
		{play: func(c *combatClock) { check(c, first); replace(c, next) }, saved: saved(next)},
		{play: func(c *combatClock) { check(c, next) }, saved: saved(next)},
	})
}
