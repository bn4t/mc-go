package server

import (
	"strings"

	"mc-go/internal/world"
)

// A placement consumes block data and properties. The block entity
// stores any remaining additions after extracting its own fields.
func placedBlockComponents(held ItemStack) map[string]any {
	held.BlockEntityData = itemBlockEntityData{}
	held.BlockState, held.stateWire, held.BlockStateRemoved = "", "", false
	components := itemComponentsNBT(held)
	for k := range components {
		if strings.HasPrefix(k, "!") {
			delete(components, k)
		}
	}
	return components
}

// The item can supply saved machine settings only for the type that
// actually landed. Item components then replace the implicit fields,
// even when the typed data carried its own name, lock or inventory.
func (s *Server) applyPlacedStorage(d *dimension, pos world.Pos, state world.Block, held ItemStack) bool {
	spec, ok := blockEntityOf(state)
	if !ok {
		return false
	}
	if spec.name == hiveBlockID {
		s.placeHive(d, pos, held)
		return true
	}
	if spec.name == skullBlockEntityID {
		s.placeSkull(d, pos, held)
		return true
	}
	if spec.name == potBlockID {
		s.placeDecoratedPot(d, pos, held)
		return true
	}
	if spec.name == "minecraft:banner" {
		s.placeBannerBlock(d, pos, held)
		return true
	}
	if shelfOrCampfireSlots(spec.name) > 0 {
		s.placeShelfOrCampfire(d, pos, spec.name, held)
		return true
	}
	switch spec.name {
	case "minecraft:chest", "minecraft:trapped_chest", "minecraft:barrel", "minecraft:shulker_box",
		"minecraft:dispenser", "minecraft:dropper", "minecraft:crafter", "minecraft:brewing_stand",
		"minecraft:hopper", "minecraft:furnace", "minecraft:blast_furnace", "minecraft:smoker",
		"minecraft:beacon", "minecraft:comparator":
	default:
		return false
	}
	if data := held.BlockEntityData; data.Type == spec.name {
		if fields := data.compound(); fields != nil {
			fields["id"] = spec.name
			fields["x"], fields["y"], fields["z"] = int32(pos.X), int32(pos.Y), int32(pos.Z)
			s.restoreBlockEntity(d, fields)
		}
	}
	if spec.name == "minecraft:comparator" {
		return true
	}
	var name any
	if held.Name != "" {
		name = componentNBTValue(held.Name, held.NameComp)
	}
	restoreContainerName(d, pos, name)
	if held.ContainerLock != "" {
		s.restoreContainerLock(d, pos, held.ContainerLock.compound())
	} else {
		delete(d.beLocks, pos)
	}
	// Use the destination's capacity. No inventory interaction should
	// unpack an armed table while placing its block.
	fill := func(slots []ItemStack) {
		clear(slots)
		if held.Contents != nil {
			copy(slots, held.Contents[:])
		}
	}
	switch spec.name {
	case "minecraft:beacon":
	case "minecraft:chest", "minecraft:trapped_chest":
		c := s.chestAt(d, pos)
		d.chests.mu.Lock()
		fill(c.slots[:])
		if held.LootTable != "" {
			c.lootTable, c.lootSeed = held.LootTable, held.LootSeed
		}
		d.chests.mu.Unlock()
	case "minecraft:hopper":
		h := s.hopperAt(d, pos)
		d.hoppers.mu.Lock()
		fill(h.slots[:])
		if held.LootTable != "" {
			h.lootTable, h.lootSeed = held.LootTable, held.LootSeed
		}
		d.hoppers.mu.Unlock()
	case "minecraft:furnace", "minecraft:blast_furnace", "minecraft:smoker":
		f := s.furnaceAt(d, pos)
		d.furnaces.mu.Lock()
		fill(f.slots[:])
		d.furnaces.mu.Unlock()
	default:
		if c := s.containerAt(d, pos); c != nil {
			d.containers.mu.Lock()
			fill(c.slots)
			if held.LootTable != "" && !c.spec.brew {
				c.lootTable, c.lootSeed = held.LootTable, held.LootSeed
			}
			d.containers.mu.Unlock()
		}
	}
	return true
}
