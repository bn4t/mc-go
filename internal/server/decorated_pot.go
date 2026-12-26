package server

import (
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

const potBlockID = "minecraft:decorated_pot"

// Block records tolerate bad entries and apply the four-side limit
// after filtering. A command component instead validates the entire list.
func savedPotSides(value any) string {
	list, _ := value.(nbt.List)
	parts := make([]string, 0, 4)
	for _, entry := range list.Items {
		raw, ok := entry.(string)
		if !ok {
			continue
		}
		name := strings.TrimPrefix(componentResourceID(raw), "minecraft:")
		if _, known := world.ItemID(name); !known {
			continue
		}
		parts = append(parts, name)
		if len(parts) == 4 {
			break
		}
	}
	sides := potSides(parts)
	if sides == plainPotSides {
		return ""
	}
	return sides
}

func decoratedPotFields(src map[string]any) map[string]any {
	fields := map[string]any{}
	if sides := savedPotSides(src["sherds"]); sides != "" {
		patch := map[string]any{}
		itemStructuredComponentsNBT(patch, ItemStack{PotDeco: sides})
		fields["sherds"] = patch[potComponent]
	}
	if raw, ok := src["components"].(map[string]any); ok && len(raw) > 0 {
		c := cloneNBTValue(raw).(map[string]any)
		// Saved component entries can use the short item notation. Keep
		// their values here even when the block overrides them on pickup.
		for _, key := range []string{potComponent, containerComponent} {
			if v, ok := c[key]; ok {
				it, _, valid := parseItemPatch(key+"="+componentSNBT(v), 0)
				delete(c, key)
				if valid {
					if value, present := itemTemplateComponentsNBT(it)[key]; present {
						c[key] = value
					}
				}
			}
		}
		if len(c) != 0 {
			fields["components"] = c
		}
	}
	if table, ok := src["LootTable"].(string); ok {
		if id, valid := jigsawIdentifier(table); valid {
			fields["LootTable"] = id
			if seed, _ := nbtCodecLong(src["LootTableSeed"]); seed != 0 {
				fields["LootTableSeed"] = seed
			}
			return fields
		}
	}
	if value, ok := src["item"].(map[string]any); ok {
		item := itemFromNBT(value)
		// A saved item with a missing or invalid count defaults to one.
		// This load path does not apply the item's normal stack limit.
		item.Count, _ = nbtCodecInt(value["count"])
		if item.Count < 1 || item.Count > 99 {
			item.Count = 1
		}
		if !item.Empty() {
			fields["item"] = itemNBT(item)
		}
	}
	return fields
}

func (s *Server) placeDecoratedPot(d *dimension, pos world.Pos, held ItemStack) {
	fields := map[string]any{}
	if held.BlockEntityData.Type == potBlockID {
		data := held.BlockEntityData.compound()
		fields["LootTable"] = data["LootTable"]
		fields["LootTableSeed"] = data["LootTableSeed"]
	}
	item := held.containedAt(0)
	held.Contents, held.ExtraContents, held.ContainerWidth = nil, nil, 0
	components := placedBlockComponents(held)
	if sides, ok := components[potComponent]; ok {
		fields["sherds"] = sides
		delete(components, potComponent)
	}
	if len(components) > 0 {
		fields["components"] = components
	}
	s.restoreGenericBlockEntity(d, pos, potBlockID, fields)
	if g := d.genericBE[pos]; g != nil && g.id == potBlockID {
		g.componentOrder = held.retainedComponentOrder(components)
		// Placement applies the inventory after the saved fields. It can
		// coexist with a pending table until the next save and reload.
		if !item.Empty() {
			g.fields["item"] = itemNBT(item)
		}
	}
}

func pickDecoratedPot(g *genericBlockEntity, stack *ItemStack, includeData bool) {
	sides := savedPotSides(g.fields["sherds"])
	if !includeData {
		stack.PotDeco = sides
		return
	}
	c, _ := g.fields["components"].(map[string]any)
	if len(c) > 0 {
		*stack = itemFromNBT(map[string]any{"id": potBlockID, "components": c})
	}
	stack.PotDeco, stack.PotDecoRemoved = sides, false
	stack.Contents, stack.ExtraContents, stack.ContainerWidth, stack.ContainerRemoved = nil, nil, 0, false
	if value, ok := g.fields["item"].(map[string]any); ok {
		if item := itemFromNBT(value); !item.Empty() {
			stack.putContained(0, item)
		}
	}
	// A pot's pending table travels in the typed block data. A separate
	// container_loot addition on the original item remains independent.
	if table, ok := g.fields["LootTable"].(string); ok {
		data := map[string]any{"LootTable": table}
		if seed, ok := g.fields["LootTableSeed"]; ok {
			data["LootTableSeed"] = seed
		}
		stack.BlockEntityData, _ = newItemBlockEntityData(potBlockID, data)
	}
	if g.componentOrder != "" {
		stack.rememberPatchOrder(string([]byte{compPotDeco, compBlockEntityData}) + g.componentOrder + string([]byte{compContainer}))
	} else {
		keys := append([]string{"pot_decorations", "block_entity_data"}, nbt.OrderedKeys(c)...)
		stack.rememberComponentKeys(append(keys, "container"))
	}
}
