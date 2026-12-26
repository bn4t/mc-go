//go:build blackbox

package blackbox

import "testing"

func TestGliderNativeHandoff(t *testing.T) {
	exchangeHotbarBB(t, "WingKeeper", savedHotbarBB{
		{"elytra[!glider]", map[string]any{"!minecraft:glider": map[string]any{}}},
		{"iron_chestplate[glider={},damage=23]", map[string]any{"minecraft:glider": map[string]any{}, "minecraft:damage": int32(23)}},
		{`stone[glider={},equippable={slot:"mainhand"}]`, map[string]any{"minecraft:glider": map[string]any{}, "minecraft:equippable": map[string]any{"slot": "mainhand"}}},
		{"elytra[glider={}]", nil},
	}, savedHotbarBB{
		{"elytra[damage=430]", map[string]any{"minecraft:damage": int32(430)}},
		{"iron_chestplate[!glider]", nil},
		{`iron_sword[glider={},equippable={slot:"saddle"},damage=249,!repair_cost]`, map[string]any{"minecraft:glider": map[string]any{}, "minecraft:equippable": map[string]any{"slot": "saddle"}, "minecraft:damage": int32(249), "!minecraft:repair_cost": map[string]any{}}},
		{"elytra[!equippable,!glider]", map[string]any{"!minecraft:equippable": map[string]any{}, "!minecraft:glider": map[string]any{}}},
	})
}
