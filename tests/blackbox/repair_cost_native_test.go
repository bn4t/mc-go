//go:build blackbox

package blackbox

import "testing"

func TestRepairCostNativeHandoff(t *testing.T) {
	exchangeHotbarBB(t, "ForgeKeeper", savedHotbarBB{
		{"stone[!repair_cost]", map[string]any{"!minecraft:repair_cost": map[string]any{}}},
		{"diamond_sword[repair_cost=2147483647]", map[string]any{"minecraft:repair_cost": int32(2147483647)}},
		{"saddle[!equippable,!repair_cost]", map[string]any{"!minecraft:equippable": map[string]any{}, "!minecraft:repair_cost": map[string]any{}}},
		{"paper[repair_cost=0]", nil},
	}, savedHotbarBB{
		{"stone[repair_cost=15]", map[string]any{"minecraft:repair_cost": int32(15)}},
		{"diamond_sword[!repair_cost]", map[string]any{"!minecraft:repair_cost": map[string]any{}}},
		{"saddle[repair_cost=1]", map[string]any{"minecraft:repair_cost": int32(1)}},
		{"paper[!repair_cost]", map[string]any{"!minecraft:repair_cost": map[string]any{}}},
	})
}
