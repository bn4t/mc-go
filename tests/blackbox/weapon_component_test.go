//go:build blackbox

package blackbox

import "testing"

func TestWeaponComponentParity(t *testing.T) {
	checkItemPatchCases(t, []patchCaseBB{
		{"iron_sword[!weapon]", "01bf0700011d", `{components: {"!minecraft:weapon": {}}, count: 1, id: "minecraft:iron_sword"}`},
		{"iron_axe[!weapon]", "01c20700011d", `{components: {"!minecraft:weapon": {}}, count: 1, id: "minecraft:iron_axe"}`},
		{"stick[!weapon]", "01ce070000", `{count: 1, id: "minecraft:stick"}`},
		{"iron_sword[weapon={}]", "01bf070000", `{count: 1, id: "minecraft:iron_sword"}`},
		{"iron_sword[weapon={item_damage_per_attack:1,disable_blocking_for_seconds:0f}]", "01bf070000", `{count: 1, id: "minecraft:iron_sword"}`},
		{"iron_sword[weapon={item_damage_per_attack:0}]", "01bf0701001d0000000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 0}}, count: 1, id: "minecraft:iron_sword"}`},
		{"iron_sword[weapon={item_damage_per_attack:2}]", "01bf0701001d0200000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 2}}, count: 1, id: "minecraft:iron_sword"}`},
		{"iron_axe[weapon={}]", "01c20701001d0100000000", `{components: {"minecraft:weapon": {}}, count: 1, id: "minecraft:iron_axe"}`},
		{"iron_axe[weapon={item_damage_per_attack:2}]", "01c20701001d0200000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 2}}, count: 1, id: "minecraft:iron_axe"}`},
		{"iron_axe[weapon={disable_blocking_for_seconds:5f,item_damage_per_attack:2}]", "01c2070000", `{count: 1, id: "minecraft:iron_axe"}`},
		{"stick[weapon={}]", "01ce0701001d0100000000", `{components: {"minecraft:weapon": {}}, count: 1, id: "minecraft:stick"}`},
		{"stick[weapon={item_damage_per_attack:0}]", "01ce0701001d0000000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 0}}, count: 1, id: "minecraft:stick"}`},
		{"stick[weapon={item_damage_per_attack:5,disable_blocking_for_seconds:0.125f}]", "01ce0701001d053e000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 5, disable_blocking_for_seconds: 0.125f}}, count: 1, id: "minecraft:stick"}`},
		{"stick[weapon={disable_blocking_for_seconds:5f,item_damage_per_attack:3}]", "01ce0701001d0340a00000", `{components: {"minecraft:weapon": {item_damage_per_attack: 3, disable_blocking_for_seconds: 5.0f}}, count: 1, id: "minecraft:stick"}`},
		{"stick[weapon={extra:12,foo:false}]", "01ce0701001d0100000000", `{components: {"minecraft:weapon": {}}, count: 1, id: "minecraft:stick"}`},
		{"iron_sword[weapon={item_damage_per_attack:7},damage=13]", "01bf0702001d0700000000030d", `{components: {"minecraft:weapon": {item_damage_per_attack: 7}, "minecraft:damage": 13}, count: 1, id: "minecraft:iron_sword"}`},
		{"iron_sword[damage=13,weapon={item_damage_per_attack:7}]", "01bf070200030d1d0700000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 7}, "minecraft:damage": 13}, count: 1, id: "minecraft:iron_sword"}`},
		{"stick[weapon={item_damage_per_attack:1.75d,disable_blocking_for_seconds:1}]", "01ce0701001d013f800000", `{components: {"minecraft:weapon": {disable_blocking_for_seconds: 1.0f}}, count: 1, id: "minecraft:stick"}`},
		{"stick[weapon={item_damage_per_attack:2147483647,disable_blocking_for_seconds:3.4028235E38f}]", "01ce0701001dffffffff077f7fffff", `{components: {"minecraft:weapon": {item_damage_per_attack: 2147483647, disable_blocking_for_seconds: 3.4028235E38f}}, count: 1, id: "minecraft:stick"}`},
		{"stick[weapon={item_damage_per_attack:0.9d}]", "01ce0701001d0000000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 0}}, count: 1, id: "minecraft:stick"}`},
		{"stick[weapon={item_damage_per_attack:-0.9d}]", "01ce0701001d0000000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 0}}, count: 1, id: "minecraft:stick"}`},
		{"stick[weapon={item_damage_per_attack:65536}]", "01ce0701001d80800400000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 65536}}, count: 1, id: "minecraft:stick"}`},
		{"stick[weapon={disable_blocking_for_seconds:0.0f}]", "01ce0701001d0100000000", `{components: {"minecraft:weapon": {}}, count: 1, id: "minecraft:stick"}`},
		{"stick[weapon={disable_blocking_for_seconds:10000000000d}]", "01ce0701001d01501502f9", `{components: {"minecraft:weapon": {disable_blocking_for_seconds: 1.0E10f}}, count: 1, id: "minecraft:stick"}`},
		{"iron_axe[weapon={disable_blocking_for_seconds:0.5f},custom_name=\"Chisel\"]", "01c20702001d013f0000000608000643686973656c", `{components: {"minecraft:weapon": {disable_blocking_for_seconds: 0.5f}, "minecraft:custom_name": "Chisel"}, count: 1, id: "minecraft:iron_axe"}`},
		{"iron_sword[!weapon,!repair_cost]", "01bf0700021d13", `{components: {"!minecraft:weapon": {}, "!minecraft:repair_cost": {}}, count: 1, id: "minecraft:iron_sword"}`},
		{"iron_sword[glider={},!weapon]", "01bf070101221d", `{components: {"minecraft:glider": {}, "!minecraft:weapon": {}}, count: 1, id: "minecraft:iron_sword"}`},
		{"wooden_sword[weapon={disable_blocking_for_seconds:10f},use_cooldown={seconds:1.0f}]", "01ab0702001d01412000001a3f80000000", `{components: {"minecraft:weapon": {disable_blocking_for_seconds: 10.0f}, "minecraft:use_cooldown": {seconds: 1.0f}}, count: 1, id: "minecraft:wooden_sword"}`},
		{"stick[weapon={item_damage_per_attack:1.2e20d}]", "01ce0701001dffffffff0700000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 2147483647}}, count: 1, id: "minecraft:stick"}`},
		{"stick[weapon={disable_blocking_for_seconds:-0.0f}]", "01ce0701001d0100000000", `{components: {"minecraft:weapon": {}}, count: 1, id: "minecraft:stick"}`},
		{"iron_sword[weapon={disable_blocking_for_seconds:-0.0f}]", "01bf070000", `{count: 1, id: "minecraft:iron_sword"}`},
		{"stick[weapon={item_damage_per_attack:0b}]", "01ce0701001d0000000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 0}}, count: 1, id: "minecraft:stick"}`},
		{"stick[weapon={item_damage_per_attack:12s}]", "01ce0701001d0c00000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 12}}, count: 1, id: "minecraft:stick"}`},
		{"iron_sword[weapon={disable_blocking_for_seconds:1},damage=0]", "01bf0701001d013f800000", `{components: {"minecraft:weapon": {disable_blocking_for_seconds: 1.0f}}, count: 1, id: "minecraft:iron_sword"}`},
		{"iron_axe[weapon={item_damage_per_attack:2,disable_blocking_for_seconds:5.00000001d}]", "01c2070000", `{count: 1, id: "minecraft:iron_axe"}`},
	}, []patchErrorBB{
		{"stick[weapon={item_damage_per_attack:2147483648L}]", "arguments.item.component.malformed,literal", []any{"minecraft:weapon", "Value must be non-negative: -2147483648"}},
		{"stick[weapon={item_damage_per_attack:-1}]", "arguments.item.component.malformed,literal", []any{"minecraft:weapon", "Value must be non-negative: -1"}},
		{"stick[weapon={disable_blocking_for_seconds:-0.1f}]", "arguments.item.component.malformed,literal", []any{"minecraft:weapon", "Value must be non-negative: -0.1"}},
		{"stick[weapon={disable_blocking_for_seconds:1.0E45d}]", "arguments.item.component.malformed,literal", []any{"minecraft:weapon", "Value must be non-negative: Infinity"}},
		{"stick[weapon={item_damage_per_attack:\"6\"}]", "arguments.item.component.malformed,literal", []any{"minecraft:weapon", "Not a number"}},
		{"stick[weapon={disable_blocking_for_seconds:foo}]", "arguments.item.component.malformed,literal", []any{"minecraft:weapon", "Not a number"}},
		{"stick[weapon=7]", "arguments.item.component.malformed,literal", []any{"minecraft:weapon", "Not a map: 7"}},
		{"stick[weapon=[]]", "arguments.item.component.malformed,literal", []any{"minecraft:weapon", "Not a map: []"}},
		{"stick[weapon=false]", "arguments.item.component.malformed,literal", []any{"minecraft:weapon", "Not a map: 0b"}},
		{"stick[weapon={item_damage_per_attack:3},!weapon]", "arguments.item.component.repeated", []any{"minecraft:weapon"}},
		{"stick[weapon={item_damage_per_attack:0},weapon={}]", "arguments.item.component.repeated", []any{"minecraft:weapon"}},
		{"stick[weapon={item_damage_per_attack:-7,disable_blocking_for_seconds:-2.5}]", "arguments.item.component.malformed,literal", []any{"minecraft:weapon", "Value must be non-negative: -2.5; Value must be non-negative: -7"}},
		{"stick[weapon={item_damage_per_attack:foo,disable_blocking_for_seconds:bar}]", "arguments.item.component.malformed,literal", []any{"minecraft:weapon", "Not a number; Not a number"}},
		{"stick[weapon={item_damage_per_attack:-1.2e20d}]", "arguments.item.component.malformed,literal", []any{"minecraft:weapon", "Value must be non-negative: -2147483648"}},
		{"stick[!weapon,weapon={}]", "arguments.item.component.repeated", []any{"minecraft:weapon"}},
		{"stick[!weapon,!weapon]", "arguments.item.component.repeated", []any{"minecraft:weapon"}},
	})
}

func TestWeaponCostParity(t *testing.T) {
	checkWeaponCosts(t, []patchCaseBB{
		{"iron_sword[!weapon]", "", `{components: {"!minecraft:weapon": {}}, count: 1, id: "minecraft:iron_sword"}`},
		{"iron_sword[weapon={item_damage_per_attack:4}]", "01bf0702001d04000000000304", `{components: {"minecraft:weapon": {item_damage_per_attack: 4}, "minecraft:damage": 4}, count: 1, id: "minecraft:iron_sword"}`},
		{"iron_sword[weapon={}]", "01bf0701000301", `{components: {"minecraft:damage": 1}, count: 1, id: "minecraft:iron_sword"}`},
		{"iron_sword[weapon={item_damage_per_attack:0}]", "", `{components: {"minecraft:weapon": {item_damage_per_attack: 0}}, count: 1, id: "minecraft:iron_sword"}`},
		{"iron_sword[damage=248,weapon={item_damage_per_attack:2}]", "00", ``},
		{"stick[weapon={item_damage_per_attack:2}]", "", `{components: {"minecraft:weapon": {item_damage_per_attack: 2}}, count: 1, id: "minecraft:stick"}`},
		{"stick[weapon={}]", "", `{components: {"minecraft:weapon": {}}, count: 1, id: "minecraft:stick"}`},
		{"iron_sword[damage=2147483647]", "00", ``},
		{"iron_sword[damage=248,weapon={item_damage_per_attack:2147483647}]", "01bf0701001dffffffff0700000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 2147483647}}, count: 1, id: "minecraft:iron_sword"}`},
		{"iron_sword[damage=20,weapon={item_damage_per_attack:2147483630}]", "01bf0701001deeffffff0700000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 2147483630}}, count: 1, id: "minecraft:iron_sword"}`},
		{"iron_sword[damage=999]", "00", ``},
		{"iron_sword[damage=999,weapon={item_damage_per_attack:0}]", "", `{components: {"minecraft:weapon": {item_damage_per_attack: 0}, "minecraft:damage": 999}, count: 1, id: "minecraft:iron_sword"}`},
	})
}
