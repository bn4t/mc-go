package server

import (
	"strings"

	"mc-go/internal/world"
)

// A pick starts with the owning block, regardless of the state's
// facing, waterlogging or other placement properties. The placement
// index includes standing and wall variants and seed-to-crop mappings.
func pickedBlockStack(state world.Block) ItemStack {
	block := bstate(state)
	item := blockItemOf(block)
	if item == "" {
		item = blockPickAlternative(block, state)
	}
	id, found := world.ItemID(item)
	if !found || id == 0 {
		return ItemStack{}
	}
	stack := ItemStack{ID: id, Count: 1}
	if block == "light" {
		if level, ok := world.StateProperty(state, "level"); ok && level != "15" {
			stack.BlockState = "level=" + level
		}
	}
	return stack
}

// Some blocks yield an item that places a different block. In
// particular a pot gives its plant and a candle cake gives the cake.
func blockPickAlternative(block string, state world.Block) string {
	switch block {
	case "attached_melon_stem":
		return "melon_seeds"
	case "attached_pumpkin_stem":
		return "pumpkin_seeds"
	case "bamboo_sapling":
		return "bamboo"
	case "big_dripleaf_stem":
		return "big_dripleaf"
	case "cave_vines_plant":
		return "glow_berries"
	case "kelp_plant", "weeping_vines_plant", "twisting_vines_plant":
		return strings.TrimSuffix(block, "_plant")
	case "water_cauldron", "lava_cauldron", "powder_snow_cauldron":
		return "cauldron"
	case "piston_head":
		if kind, _ := world.StateProperty(state, "type"); kind == "sticky" {
			return "sticky_piston"
		}
		return "piston"
	case "tall_seagrass":
		return "seagrass"
	case "potted_azalea_bush":
		return "azalea"
	case "potted_flowering_azalea_bush":
		return "flowering_azalea"
	}
	if plant, potted := strings.CutPrefix(block, "potted_"); potted {
		return plant
	}
	if block == "candle_cake" || strings.HasSuffix(block, "_candle_cake") {
		return "cake"
	}
	return ""
}
