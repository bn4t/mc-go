//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/internal/nbt"
)

func TestSkullNativeHandoff(t *testing.T) {
	signed := map[string]any{"name": "User", "id": []int32{1, 2, 3, 4}, "properties": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"name": "one", "value": "val", "signature": "signed"}, map[string]any{"name": "two", "value": "more"}}}}
	cases := []storageHandoffBlock{
		{4, "player_head", "skull", `{profile:{name:"User",id:[I;1,2,3,4],properties:[{name:"one",value:"val",signature:"signed"},{name:"two",value:"more"}]},custom_name:"Display"}`, map[string]any{"profile": signed, "custom_name": "Display"}},
		{5, "zombie_head", "skull", `{custom_name:{text:"Guard",bold:1b},note_block_sound:"block.note_block.harp"}`, map[string]any{"custom_name": map[string]any{"text": "Guard", "bold": int8(1)}, "note_block_sound": "minecraft:block.note_block.harp"}},
		{6, "piglin_head", "skull", `{profile:{id:[I;1,-2,3,-4]},components:{"minecraft:repair_cost":3}}`, map[string]any{"profile": map[string]any{"id": []int32{1, -2, 3, -4}}, "components": map[string]any{"minecraft:repair_cost": int32(3)}}},
		{8, "player_head", "skull", `{profile:{name:"Probe",texture:"demo:a",model:"wide",cape:"demo:b",elytra:"demo:c"}}`, map[string]any{"profile": map[string]any{"name": "Probe", "texture": "demo:a", "model": "wide", "cape": "demo:b", "elytra": "demo:c"}}},
		{9, "skeleton_skull", "skull", `{custom_name:"Bones",note_block_sound:"demo:sound",profile:"Owner"}`, map[string]any{"custom_name": "Bones", "note_block_sound": "demo:sound", "profile": map[string]any{"name": "Owner"}}},
		{10, "creeper_head", "skull", `{profile:{name:"Guest",id:[I;1,2,3]},custom_name:"Name"}`, map[string]any{"custom_name": "Name"}},
	}
	runStorageNativeHandoff(t, "ColdHeads", "skulls", cases, 3)
}
