package server

import (
	"reflect"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

const hiveBlockID = "minecraft:beehive"

// A saved position accepts numeric NBT lists and the three array types.
// Only the first three coordinates survive on a hive.
func hiveFlowerPos(value any) []int32 {
	var pos [3]int32
	switch v := value.(type) {
	case []int32:
		if len(v) < 3 {
			return nil
		}
		copy(pos[:], v)
	case []byte:
		if len(v) < 3 {
			return nil
		}
		for i := range pos {
			pos[i] = int32(int8(v[i]))
		}
	case []int64:
		if len(v) < 3 {
			return nil
		}
		for i := range pos {
			pos[i] = int32(v[i])
		}
	case nbt.List:
		if len(v.Items) < 3 {
			return nil
		}
		for i := range pos {
			n, ok := nbtCodecInt(v.Items[i])
			if !ok {
				return nil
			}
			pos[i] = n
		}
	default:
		return nil
	}
	return pos[:]
}

// A hive skips individual malformed occupants. Item commands instead
// report all failures and reject the list as a whole.
func savedHiveRecords(value any) nbt.List {
	list, _ := value.(nbt.List)
	var saved nbt.List
	for _, v := range list.Items {
		record, _ := v.(map[string]any)
		ticks, ok := nbtCodecInt(record["ticks_in_hive"])
		if !ok {
			continue
		}
		minimum, ok := nbtCodecInt(record["min_ticks_in_hive"])
		if !ok {
			continue
		}
		data, _ := record["entity_data"].(map[string]any)
		if raw, ok := record["entity_data"].(string); ok {
			data, _ = itemCustomDataValue(&snbtTag{kind: snbtString, str: raw}, false)
		}
		if normalizeOccupantData(data) != "" {
			continue
		}
		saved.Elem = nbt.TagCompound
		saved.Items = append(saved.Items, map[string]any{"entity_data": data, "ticks_in_hive": ticks, "min_ticks_in_hive": minimum})
	}
	return saved
}

func hiveFields(src map[string]any) map[string]any {
	out := map[string]any{"bees": savedHiveRecords(src["bees"])}
	if flower := hiveFlowerPos(src["flower_pos"]); flower != nil {
		out["flower_pos"] = flower
	}
	if c, ok := src["components"].(map[string]any); ok {
		components := map[string]any{}
		domain := builtinDomain(ProtocolVersion, "minecraft:data_component_type")
		for k, value := range c {
			key := componentResourceID(k)
			if _, ok := domain.byName[key]; !ok {
				continue
			}
			switch key {
			case beesComponent:
				if _, ok := value.(nbt.List); !ok {
					continue
				}
				value = savedHiveRecords(value)
			case blockEntityComponent:
				fields, _ := value.(map[string]any)
				id, _ := fields["id"].(string)
				name, valid := jigsawIdentifier(id)
				if _, ok := builtinDomain(ProtocolVersion, blockEntityTypeRegistry).byName[name]; !ok || !valid {
					continue
				}
				fields["id"] = name
			case blockStateComponent:
				props, ok := value.(map[string]any)
				if !ok {
					continue
				}
				for name, val := range props {
					if _, ok := val.(string); !ok {
						delete(props, name)
					}
				}
			}
			components[key] = value
		}
		if len(components) > 0 {
			out["components"] = components
		}
	}
	return out
}

func hiveRecords(fields map[string]any, n int32) nbt.List {
	if n <= 0 {
		return nbt.List{}
	}
	list, _ := fields["bees"].(nbt.List)
	if len(list.Items) >= int(n) {
		list.Items = list.Items[:n]
		return list
	}
	list.Items = append([]any(nil), list.Items...)
	list.Elem = nbt.TagCompound
	for len(list.Items) < int(n) {
		list.Items = append(list.Items, defaultBeeRecord())
	}
	return list
}

func (g *genericBlockEntity) rememberHiveKeys(root *snbtTag) {
	if g == nil || g.id != hiveBlockID || root == nil {
		return
	}
	orders := compoundKeyOrders{}
	if components := root.vals["components"]; components != nil {
		c, _ := g.fields["components"].(map[string]any)
		for key, value := range components.vals {
			if componentResourceID(key) == blockStateComponent {
				orders.fromTag(c[blockStateComponent], value)
			}
		}
	}
	tag := root.vals["bees"]
	if tag != nil {
		g.rememberBeeKeys(orders, tag)
	}
	if len(orders) > 0 {
		g.hiveKeys = orders
	}
}

func (g *genericBlockEntity) rememberBeeKeys(orders compoundKeyOrders, tag *snbtTag) {
	list, _ := g.fields["bees"].(nbt.List)
	index := 0
	for _, entry := range tag.items {
		if index >= len(list.Items) {
			break
		}
		if len(tag.items) != len(list.Items) {
			if _, problem := decodeBeeRecord(entry); problem != "" {
				continue
			}
		}
		record := list.Items[index].(map[string]any)
		orders.fromTag(record["entity_data"], entry.vals["entity_data"])
		index++
	}
}

func (s *Server) placeHive(d *dimension, pos world.Pos, held ItemStack) {
	fields := map[string]any{}
	if held.BlockEntityData.Type == hiveBlockID {
		fields["flower_pos"] = held.BlockEntityData.compound()["flower_pos"]
	}
	components := placedBlockComponents(held)
	fields["bees"] = components[beesComponent]
	delete(components, beesComponent)
	if len(components) > 0 {
		fields["components"] = components
	}
	s.restoreGenericBlockEntity(d, pos, hiveBlockID, fields)
	if g := d.genericBE[pos]; g != nil && g.id == hiveBlockID {
		g.componentOrder = held.retainedComponentOrder(components)
		// Retain per-compound ordering independently of the current timers.
		if held.beeWire != "" {
			r := protocol.NewPacketReader([]byte(held.beeWire))
			keys := compoundKeyOrders{}
			if list, err := readOccupantList(r, keys); err == nil && r.Remaining() == 0 && int32(len(list.Items)) == held.Bees {
				g.fields["bees"], g.hiveKeys = list, keys
			}
		}
	}
}

func pickHive(g *genericBlockEntity, count int32, stack *ItemStack) {
	state := stack.BlockState
	flower, _ := g.fields["flower_pos"].([]int32)
	c, _ := g.fields["components"].(map[string]any)
	if len(c) > 0 {
		name, _ := world.ItemName(stack.ID)
		*stack = itemFromNBT(map[string]any{"id": "minecraft:" + name, "components": c})
		// A stored property map takes precedence even when it is
		// equal to the item prototype and the resulting patch is empty.
		if props, ok := c[blockStateComponent].(map[string]any); !ok {
			stack.BlockState = state
		} else if order := g.hiveKeys[reflect.ValueOf(props)]; len(order) > 0 {
			stack.setBlockState(props, nbt.OrderedKeysSeq(props, order))
			stack.normalizeBlockState()
		}
	}
	if len(flower) == 3 && stack.BlockEntityData.Type == "" {
		stack.BlockEntityData, _ = newItemBlockEntityData(hiveBlockID, map[string]any{"flower_pos": flower})
	}
	_ = stack.setBeeRecords(hiveRecords(g.fields, count), g.hiveKeys)
	stack.normalizeBees()
	var prefix []byte
	if state != "" {
		prefix = append(prefix, compBlockState)
	}
	if len(flower) == 3 {
		prefix = append(prefix, compBlockEntityData)
	}
	order := g.componentOrder
	if order == "" {
		order = componentKeyOrder(nbt.OrderedKeys(c))
	}
	stack.rememberPatchOrder(string(prefix) + order + string([]byte{compBees}))
}
