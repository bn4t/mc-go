//go:build blackbox

package blackbox

import "testing"

func TestDurabilityNativeHandoff(t *testing.T) {
	unit := map[string]any{}
	exchangeHotbarBB(t, "LimitKeeper", savedHotbarBB{
		{"iron_sword[!damage]", map[string]any{"!minecraft:damage": unit}},
		{"stick[damage=0]", map[string]any{"minecraft:damage": int32(0)}},
		{"iron_sword[!max_damage,max_stack_size=8]", map[string]any{"!minecraft:max_damage": unit, "minecraft:max_stack_size": int32(8)}},
		{"iron_sword[!max_stack_size,max_damage=12,damage=999]", map[string]any{"!minecraft:max_stack_size": unit, "minecraft:max_damage": int32(12), "minecraft:damage": int32(999)}},
		{"stick[unbreakable={},max_stack_size=1,max_damage=2,damage=0,weapon={}]", map[string]any{"minecraft:unbreakable": unit, "minecraft:max_stack_size": int32(1), "minecraft:max_damage": int32(2), "minecraft:damage": int32(0), "minecraft:weapon": unit}},
		{"iron_sword[max_stack_size=1,max_damage=250,damage=0]", nil},
	}, savedHotbarBB{
		{"iron_sword[damage=1,unbreakable={},weapon={item_damage_per_attack:2}]", map[string]any{"minecraft:damage": int32(1), "minecraft:unbreakable": unit, "minecraft:weapon": map[string]any{"item_damage_per_attack": int32(2)}}},
		{"stick[!max_stack_size,max_damage=16]", map[string]any{"!minecraft:max_stack_size": unit, "minecraft:max_damage": int32(16)}},
		{"iron_sword[!damage,!max_damage,!max_stack_size]", map[string]any{"!minecraft:damage": unit, "!minecraft:max_damage": unit, "!minecraft:max_stack_size": unit}},
		{"iron_sword[max_damage=2147483647]", map[string]any{"minecraft:max_damage": int32(2147483647)}},
		{"stick[max_stack_size=99]", map[string]any{"minecraft:max_stack_size": int32(99)}},
		{"iron_sword[!max_damage,damage=999]", map[string]any{"!minecraft:max_damage": unit, "minecraft:damage": int32(999)}},
	})
}
