package server

import (
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// The item carries only the custom fields of a block entity. Its type
// travels as a separate registry ID. Coordinates and the chunk wrapper
// never belong to the item, and fields with dedicated components are
// removed before the remaining compound is encoded.
func (s *Server) addPickedBlockData(d *dimension, pos world.Pos, state world.Block, stack *ItemStack) {
	spec, ok := blockEntityOf(state)
	if !ok {
		return
	}
	kind := strings.TrimPrefix(spec.name, "minecraft:")
	switch kind {
	case "sign", "hanging_sign":
		text, _ := s.signAt(d, pos)
		stack.BlockEntityData, _ = newItemBlockEntityData(spec.name, signData(text))
		return
	case "chest", "trapped_chest", "barrel", "shulker_box", "dispenser", "dropper", "enchanting_table":
	case "furnace", "smoker", "blast_furnace", "brewing_stand", "hopper", "beacon", "crafter",
		"campfire", "chiseled_bookshelf", "shelf", "mob_spawner", "vault", "potent_sulfur",
		"sculk_sensor", "calibrated_sculk_sensor", "sculk_catalyst", "sculk_shrieker",
		"comparator", "jukebox", "lectern", "structure_block", "jigsaw", "test_block", "test_instance_block", "command_block":
	default:
		return
	}
	fields, _ := s.blockEntitySaveMap(d, pos)
	if fields == nil {
		fields = defaultPickFields(kind, state)
	}
	// These blocks consume the inventory but leave the other item
	// components in a separate compound. The saved fields are a copy.
	if shelfOrCampfireSlots(spec.name) > 0 {
		if c, ok := fields["components"].(map[string]any); ok && len(c) > 0 {
			delete(c, containerComponent)
			delete(c, "!"+containerComponent)
			delete(c, "minecraft:block_entity_data")
			delete(c, "minecraft:block_state")
			originalState := stack.BlockState
			*stack = modeledItemComponents(*stack, c)
			stack.BlockState = originalState
		}
	}
	if lock, ok := fields["lock"].(map[string]any); ok {
		stack.ContainerLock, _ = newContainerLockData(lock)
	}
	if table, ok := fields["LootTable"].(string); ok && table != "" {
		stack.LootTable, _ = jigsawIdentifier(table)
		stack.LootSeed, _ = fields["LootTableSeed"].(int64)
	}
	if name, ok := fields["CustomName"]; ok {
		setItemCustomName(stack, name)
	}
	switch kind {
	case "chest", "trapped_chest", "barrel", "shulker_box", "dispenser", "dropper",
		"furnace", "smoker", "blast_furnace", "brewing_stand", "hopper", "crafter",
		"campfire", "chiseled_bookshelf", "shelf":
		// Read a snapshot without opening the menu or rolling a loot table.
		items, _ := fields["Items"].(nbt.List)
		if len(items.Items) > 0 || !defaultItemComponent(stack.ID, containerComponent) {
			stack.Contents = new([shulkerSlots]ItemStack)
			itemsInto(items, stack.Contents[:])
		}
	}
	for _, key := range []string{"x", "y", "z", "id", "keepPacked", "components", "Items", "CustomName", "lock", "LootTable", "LootTableSeed"} {
		delete(fields, key)
	}
	switch kind {
	case "command_block":
		delete(fields, "conditionMet")
		delete(fields, "powered")
	case "sculk_sensor", "calibrated_sculk_sensor":
		// The internal sentinel for an idle sensor is not a saved frequency.
		if fields["last_vibration_frequency"] == int32(-1) {
			fields["last_vibration_frequency"] = int32(0)
		}
	}
	if len(fields) > 0 {
		stack.BlockEntityData, _ = orderedItemBlockEntityData(spec.name, fields, blockEntityFieldOrder(kind))
	}
	if g := d.genericBE[pos]; g != nil && shelfOrCampfireSlots(spec.name) > 0 {
		// The typed data precedes the retained components. The inventory
		// is appended in its own position after them.
		stack.rememberPatchOrder(string([]byte{compBlockState, compBlockEntityData}) + g.componentOrder)
	} else if stack.BlockEntityData.Type != "" && (stack.BlockState != "" || stack.Name != "" || stack.ContainerLock != "") {
		stack.rememberComponentKeys([]string{"block_state", "block_entity_data", "custom_name", "lock", "container", "container_loot"})
	}
}

// Several stores allocate only on first use. A pick on a fresh block
// still sees the initial timers, event listener or other persistent data.
func defaultPickFields(kind string, state world.Block) map[string]any {
	switch kind {
	case "furnace", "smoker", "blast_furnace":
		return map[string]any{"lit_total_time": int16(0), "lit_time_remaining": int16(0), "cooking_time_spent": int16(0), "cooking_total_time": int16(0), "RecipesUsed": map[string]any{}}
	case "hopper":
		return map[string]any{"TransferCooldown": int32(-1)}
	case "brewing_stand":
		return map[string]any{"BrewTime": int16(0), "Fuel": int8(0)}
	case "beacon":
		return map[string]any{"Levels": int32(0)}
	case "crafter":
		fields := map[string]any{}
		crafterNBTExtra(fields, 0, 0, 0)
		return fields
	case "campfire":
		return map[string]any{"CookingTimes": make([]int32, 4), "CookingTotalTimes": make([]int32, 4)}
	case "chiseled_bookshelf":
		return map[string]any{"last_interacted_slot": int32(-1)}
	case "shelf":
		return map[string]any{"align_items_to_bottom": int8(0)}
	case "command_block":
		return commandBlockDefaults(bstate(state))
	case "vault":
		return map[string]any{
			"server_data": map[string]any{}, "shared_data": map[string]any{},
			"config": map[string]any{"key_item": map[string]any{"id": "minecraft:trial_key", "count": int32(1)}},
		}
	}
	return genBlockEntityDefaults(kind)
}
