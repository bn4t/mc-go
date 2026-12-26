//go:build blackbox

package blackbox

import (
	"mc-go/internal/nbt"
	"testing"
)

func TestHiveNativeHandoff(t *testing.T) {
	occupant := func(kind string, ticks, minimum int32) map[string]any {
		return map[string]any{"entity_data": map[string]any{"id": "minecraft:" + kind}, "ticks_in_hive": ticks, "min_ticks_in_hive": minimum}
	}
	records := func(entries ...any) nbt.List { return nbt.List{Elem: nbt.TagCompound, Items: entries} }
	rich := occupant("bee", 44, 550)
	rich["entity_data"] = map[string]any{"id": "minecraft:bee", "HasNectar": int8(1), "Age": int32(-10), "custom": map[string]any{"v": "OK"}}
	cases := []storageHandoffBlock{
		{4, "bee_nest", "beehive", `{bees:[{entity_data:{id:"bee",Age:-10,HasNectar:1b,custom:{v:"OK"}},ticks_in_hive:44,min_ticks_in_hive:550}],flower_pos:[I;4,162,10]}`, map[string]any{"bees": records(rich), "flower_pos": []int32{4, 162, 10}}},
		{5, "beehive", "beehive", `{bees:[{entity_data:{id:"bee"},ticks_in_hive:-2,min_ticks_in_hive:1},{entity_data:{id:"cow"},ticks_in_hive:9,min_ticks_in_hive:100}],components:{"minecraft:repair_cost":2}}`, map[string]any{"bees": records(occupant("bee", -2, 1), occupant("cow", 9, 100)), "components": map[string]any{"minecraft:repair_cost": int32(2)}}},
		{6, "beehive", "beehive", `{bees:[{}],flower_pos:[I;1,2]}`, map[string]any{"bees": nbt.List{Elem: nbt.TagEnd, Items: []any{}}}},
		{8, "bee_nest", "beehive", `{bees:[{entity_data:{id:"bee"},ticks_in_hive:9b,min_ticks_in_hive:610s},{},{entity_data:{id:"bee"},ticks_in_hive:8,min_ticks_in_hive:701}],flower_pos:[I;8,162,-9]}`, map[string]any{"bees": records(occupant("bee", 9, 610), occupant("bee", 8, 701)), "flower_pos": []int32{8, 162, -9}}},
		{9, "beehive", "beehive", `{bees:[{entity_data:{id:"bee",Age:-10,HasNectar:1b,custom:{v:"OK"}},ticks_in_hive:44,min_ticks_in_hive:550}],components:{"minecraft:custom_name":"Hive"}}`, map[string]any{"bees": records(rich), "components": map[string]any{"minecraft:custom_name": "Hive"}}},
		{10, "bee_nest", "beehive", `{flower_pos:[I;0,0,0]}`, map[string]any{"bees": nbt.List{Elem: nbt.TagEnd, Items: []any{}}, "flower_pos": []int32{0, 0, 0}}},
	}
	runStorageNativeHandoff(t, "ColdHives", "bee nests and hives", cases, 3)
}
