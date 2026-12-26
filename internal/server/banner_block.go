package server

import (
	"slices"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// Banner block records use the named pattern registry and dye names.
// A malformed layer does not discard the valid layers around it.
func bannerBlockPatterns(value any) string {
	layers, _ := value.(nbt.List)
	patterns := make([]string, 0, len(layers.Items))
	for _, value := range layers.Items {
		layer, _ := value.(map[string]any)
		pattern, _ := layer["pattern"].(string)
		color, _ := layer["color"].(string)
		pattern = strings.TrimPrefix(pattern, "minecraft:")
		if _, ok := loomPatternID(pattern); !ok || !slices.Contains(loomDyeNames[:], color) {
			continue
		}
		patterns = append(patterns, pattern+":"+color)
	}
	return strings.Join(patterns, ",")
}

func bannerBlockFields(src map[string]any) map[string]any {
	fields := map[string]any{}
	var it ItemStack
	if name, ok := src["CustomName"]; ok && validAdvancementComponent(normalizedComponentNBT(name)) && setItemCustomName(&it, name) {
		fields["CustomName"] = componentNBTValue(it.Name, it.NameComp)
	}
	if it.BannerPatterns = bannerBlockPatterns(src["patterns"]); it.BannerPatterns != "" {
		components := map[string]any{}
		itemPaletteComponentsNBT(components, it)
		fields["patterns"] = components["minecraft:banner_patterns"]
	}
	if raw, ok := src["components"].(map[string]any); ok && len(raw) != 0 {
		c := cloneNBTValue(raw).(map[string]any)
		if layers, ok := c["minecraft:banner_patterns"]; ok {
			delete(c, "minecraft:banner_patterns")
			itemPaletteComponentsNBT(c, ItemStack{BannerPatterns: bannerBlockPatterns(layers)})
		}
		if len(c) > 0 {
			fields["components"] = c
		}
	}
	return fields
}

// Banner appearance is part of an ordinary pick, including a pick of
// a wall banner. The top-level fields override both component defaults.
func pickBannerBlock(g *genericBlockEntity, stack *ItemStack) {
	c, _ := g.fields["components"].(map[string]any)
	if len(c) != 0 {
		name, _ := world.ItemName(stack.ID)
		*stack = itemFromNBT(map[string]any{"id": "minecraft:" + name, "components": c})
	}
	stack.Name, stack.NameComp = "", false
	if name, ok := g.fields["CustomName"]; ok {
		setItemCustomName(stack, name)
	}
	stack.BannerPatterns = bannerBlockPatterns(g.fields["patterns"])
	if g.componentOrder != "" {
		stack.rememberPatchOrder(g.componentOrder + string([]byte{compBannerPatterns, compCustomName}))
	} else {
		keys := append(nbt.OrderedKeys(c), "banner_patterns", "custom_name")
		stack.rememberComponentKeys(keys)
	}
}

func (s *Server) placeBannerBlock(d *dimension, pos world.Pos, held ItemStack) {
	components := placedBlockComponents(held)
	fields := map[string]any{}
	if patterns, ok := components["minecraft:banner_patterns"]; ok {
		fields["patterns"] = patterns
		delete(components, "minecraft:banner_patterns")
	}
	if name, ok := components["minecraft:custom_name"]; ok {
		fields["CustomName"] = name
		delete(components, "minecraft:custom_name")
	}
	if len(components) > 0 {
		fields["components"] = components
	}
	s.restoreGenericBlockEntity(d, pos, "minecraft:banner", fields)
	if g := d.genericBE[pos]; g != nil && g.id == "minecraft:banner" {
		g.componentOrder = held.retainedComponentOrder(components)
	}
}
