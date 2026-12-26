//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/internal/nbt"
)

func TestBundleTemplatesNativeHandoff(t *testing.T) {
	entries := func(items ...any) nbt.List { return nbt.List{Elem: nbt.TagCompound, Items: items} }
	stack := func(slot int8, id string, components map[string]any) map[string]any {
		return map[string]any{"Slot": slot, "id": "minecraft:" + id, "count": int32(1), "components": components}
	}
	cases := []storageHandoffBlock{
		{7, "barrel", "barrel", `{Items:[{Slot:3b,id:"bundle",components:{"minecraft:bundle_contents":[{id:"light",components:{"minecraft:block_state":{level:"15"}}},{id:"beehive",components:{"minecraft:bees":[]}},{id:"stone",count:2}]}}]}`, map[string]any{
			"Items": entries(stack(3, "bundle", map[string]any{"minecraft:bundle_contents": entries(
				map[string]any{"id": "minecraft:light", "components": map[string]any{"minecraft:block_state": map[string]any{"level": "15"}}},
				map[string]any{"id": "minecraft:beehive", "components": map[string]any{"minecraft:bees": nbt.List{Items: []any{}}}},
				map[string]any{"id": "minecraft:stone", "count": int32(2)},
			)})),
		}},
		{8, "barrel", "barrel", `{Items:[{Slot:2b,id:"bundle",components:{"!minecraft:bundle_contents":{}}},{Slot:7b,id:"stone",components:{"minecraft:bundle_contents":[]}}]}`, map[string]any{
			"Items": entries(stack(2, "bundle", map[string]any{"!minecraft:bundle_contents": map[string]any{}}), stack(7, "stone", map[string]any{"minecraft:bundle_contents": nbt.List{Items: []any{}}})),
		}},
		{9, "barrel", "barrel", `{Items:[{Slot:1b,id:"blue_bundle",components:{"minecraft:bundle_contents":[{id:"bundle",components:{"minecraft:bundle_contents":[{id:"paper",components:{"minecraft:custom_data":{q:2,a:1}}}]}},{id:"bee_nest",components:{"!minecraft:bees":{}}}]}}]}`, map[string]any{
			"Items": entries(stack(1, "blue_bundle", map[string]any{"minecraft:bundle_contents": entries(
				map[string]any{"id": "minecraft:bundle", "components": map[string]any{"minecraft:bundle_contents": entries(map[string]any{"id": "minecraft:paper", "components": map[string]any{"minecraft:custom_data": map[string]any{"q": int32(2), "a": int32(1)}}})}},
				map[string]any{"id": "minecraft:bee_nest", "components": map[string]any{"!minecraft:bees": map[string]any{}}},
			)})),
		}},
		{10, "barrel", "barrel", `{Items:[{Slot:9b,id:"red_bundle",components:{"minecraft:bundle_contents":["stone","diamond_axe"]}}]}`, map[string]any{
			"Items": entries(stack(9, "red_bundle", map[string]any{"minecraft:bundle_contents": entries(map[string]any{"id": "minecraft:stone"}, map[string]any{"id": "minecraft:diamond_axe"})})),
		}},
	}
	runStorageNativeHandoff(t, "SavePacks", "bundle templates", cases, 2)
}
