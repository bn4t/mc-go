//go:build blackbox

package blackbox

import "testing"

func TestWeaponNativeHandoff(t *testing.T) {
	exchangeHotbarBB(t, "WeaponKeeper", savedHotbarBB{
		{"iron_sword[!weapon]", map[string]any{"!minecraft:weapon": map[string]any{}}},
		{"stick[weapon={}]", map[string]any{"minecraft:weapon": map[string]any{}}},
		{"diamond_axe[weapon={item_damage_per_attack:0,disable_blocking_for_seconds:0.125f}]", map[string]any{"minecraft:weapon": map[string]any{"item_damage_per_attack": int32(0), "disable_blocking_for_seconds": float32(.125)}}},
		{"iron_axe[weapon={item_damage_per_attack:2,disable_blocking_for_seconds:5}]", nil},
	}, savedHotbarBB{
		{"iron_sword[weapon={item_damage_per_attack:3},damage=7]", map[string]any{"minecraft:weapon": map[string]any{"item_damage_per_attack": int32(3)}, "minecraft:damage": int32(7)}},
		{"stick[weapon={disable_blocking_for_seconds:4f}]", map[string]any{"minecraft:weapon": map[string]any{"disable_blocking_for_seconds": float32(4)}}},
		{"diamond_axe[!weapon]", map[string]any{"!minecraft:weapon": map[string]any{}}},
		{"iron_axe[weapon={}]", map[string]any{"minecraft:weapon": map[string]any{}}},
	})
}
