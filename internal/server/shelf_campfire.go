package server

import (
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// These blocks save an Items list but do not use an ordinary storage menu.
func shelfOrCampfireSlots(id string) int {
	switch id {
	case "minecraft:chiseled_bookshelf":
		return 6
	case "minecraft:shelf":
		return 3
	case "minecraft:campfire":
		return 4
	}
	return 0
}

func shelfOrCampfireFields(id string, src map[string]any) map[string]any {
	slots := make([]ItemStack, shelfOrCampfireSlots(id))
	itemsInto(src["Items"], slots)
	contents := itemsNBT(slots)
	if len(contents.Items) == 0 {
		contents = nbt.List{Elem: nbt.TagEnd}
	}
	fields := map[string]any{"Items": contents}
	if c, ok := src["components"].(map[string]any); ok && len(c) != 0 {
		fields["components"] = cloneNBTValue(c)
	}
	switch id {
	case "minecraft:chiseled_bookshelf":
		slot, ok := nbtCodecInt(src["last_interacted_slot"])
		if !ok {
			slot = -1
		}
		fields["last_interacted_slot"] = slot
	case "minecraft:shelf":
		aligned, _ := nbtNumber(src["align_items_to_bottom"])
		fields["align_items_to_bottom"] = nbtBool(int8(aligned) != 0)
	case "minecraft:campfire":
		for _, key := range []string{"CookingTimes", "CookingTotalTimes"} {
			times := make([]int32, len(slots))
			raw, _ := src[key].([]int32)
			copy(times, raw)
			fields[key] = times
		}
	}
	return fields
}

func (s *Server) placeShelfOrCampfire(d *dimension, pos world.Pos, id string, held ItemStack) {
	data := map[string]any{}
	if held.BlockEntityData.Type == id {
		if fields := held.BlockEntityData.compound(); fields != nil {
			data = fields
		}
	}
	data["id"] = id
	data["x"], data["y"], data["z"] = int32(pos.X), int32(pos.Y), int32(pos.Z)
	if held.Contents != nil {
		data["Items"] = itemsNBT(held.Contents[:shelfOrCampfireSlots(id)])
	} else {
		delete(data, "Items")
	}
	// The block consumes the typed data, properties and inventory. Other
	// explicit values stay attached to the placed block for the next pick.
	held.BlockEntityData = itemBlockEntityData{}
	held.BlockState = ""
	held.Contents, held.ExtraContents = nil, nil
	held.ContainerWidth = 0
	components := itemComponentsNBT(held)
	for key := range components {
		if strings.HasPrefix(key, "!") {
			delete(components, key)
		}
	}
	delete(data, "components")
	if len(components) > 0 {
		data["components"] = components
	}
	s.restoreBlockEntity(d, data)
	if g := d.genericBE[pos]; g != nil && g.id == id && len(components) > 0 {
		g.componentOrder = held.retainedComponentOrder(components)
	}
}
