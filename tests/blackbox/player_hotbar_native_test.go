//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"mc-go/internal/nbt"
)

type savedHotbarItemBB struct {
	token      string
	components map[string]any
}

type savedHotbarBB []savedHotbarItemBB

// The live SNBT reader exposes numeric values as doubles. Keep
// the exact numeric tag types for the separate on-disk comparison.
func hotbarQueryValue(v any) any {
	switch n := v.(type) {
	case int32:
		return float64(n)
	case float32:
		return float64(n)
	case map[string]any:
		fields := make(map[string]any, len(n))
		for k, child := range n {
			fields[k] = hotbarQueryValue(child)
		}
		return fields
	}
	return v
}

// Verify both live /data output and the typed Inventory list after each
// process has exited. A successful command alone cannot witness a save.
func exchangeHotbarBB(t *testing.T, name string, first, next savedHotbarBB) {
	t.Helper()
	want := func(rows savedHotbarBB, disk bool) []any {
		var out []any
		for i, r := range rows {
			id, _, _ := strings.Cut(r.token, "[")
			st := map[string]any{"id": "minecraft:" + id, "count": float64(1), "Slot": float64(i)}
			if disk {
				st["count"] = int32(1)
				st["Slot"] = int8(i)
			}
			if len(r.components) > 0 {
				st["components"] = r.components
				if !disk {
					st["components"] = hotbarQueryValue(r.components)
				}
			}
			out = append(out, st)
		}
		return out
	}
	saved := func(rows savedHotbarBB) func(string) {
		return func(world string) {
			t.Helper()
			inv, ok := readPlayerSaveNBT(t, world, name)["Inventory"].(nbt.List)
			if !ok || inv.Elem != nbt.TagCompound || !reflect.DeepEqual(inv.Items, want(rows, true)) {
				t.Fatalf("inventory in %s: %#v, want %#v", world, inv, want(rows, true))
			}
		}
	}
	check := func(c *combatClock, rows savedHotbarBB) {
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
	replace := func(c *combatClock, rows savedHotbarBB) {
		t.Helper()
		for i, r := range rows {
			c.command(fmt.Sprintf("item replace entity @s hotbar.%d with %s", i, r.token), "commands.item.entity.set.success.single")
		}
		check(c, rows)
	}
	exchangePlayerFileBB(t, name, [3]playerFilePassBB{
		{play: func(c *combatClock) { replace(c, first) }, saved: saved(first)},
		{play: func(c *combatClock) { check(c, first); replace(c, next) }, saved: saved(next)},
		{play: func(c *combatClock) { check(c, next) }, saved: saved(next)},
	})
}
