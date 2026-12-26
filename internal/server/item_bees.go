package server

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
)

const beesComponent = "minecraft:bees"

// Saved items and chat hover items expose the same additions and removals.
func (it ItemStack) addHiveAndBlockStateComponents(comps map[string]any) {
	if it.BeesRemoved {
		comps["!"+beesComponent] = map[string]any{}
	} else if it.hasBeeRecords() {
		comps[beesComponent] = it.beeRecords()
	}
	if it.BlockStateRemoved {
		comps["!"+blockStateComponent] = map[string]any{}
	} else if it.BlockState != "" {
		comps[blockStateComponent] = it.blockStateProperties()
	}
}

func defaultBeeRecord() map[string]any {
	return map[string]any{"entity_data": map[string]any{"id": "minecraft:bee"}, "ticks_in_hive": int32(0), "min_ticks_in_hive": int32(600)}
}

// Keep old count-only stacks and ordinary 0/600 occupants identical.
// Other records use a comparable snapshot, including a present empty list.
func (it *ItemStack) setBeeRecords(list nbt.List, orders beeKeyOrders) error {
	plain := len(list.Items) > 0
	for _, v := range list.Items {
		record := v.(map[string]any)
		entity := record["entity_data"].(map[string]any)
		if len(entity) != 1 || entity["id"] != "minecraft:bee" || record["ticks_in_hive"] != int32(0) || record["min_ticks_in_hive"] != int32(600) {
			plain = false
			break
		}
	}
	var data itemCustomData
	if !plain {
		var err error
		data, err = newItemCustomData(map[string]any{"bees": list})
		if err != nil {
			return err
		}
	}
	it.beeWire = ""
	if len(orders) > 0 && data != "" {
		var ordered, canonical protocol.Buffer
		writeOccupants(&ordered, list, orders)
		writeOccupants(&canonical, list, nil)
		if !bytes.Equal(ordered.Bytes(), canonical.Bytes()) {
			it.beeWire = string(ordered.Bytes())
		}
	}
	it.Bees, it.BeeData, it.BeesRemoved = int32(len(list.Items)), data, false
	return nil
}

func (it ItemStack) beeRecords() nbt.List {
	if it.BeeData != "" {
		list, _ := it.BeeData.compound()["bees"].(nbt.List)
		return list
	}
	list := nbt.List{}
	for i := int32(0); i < it.Bees; i++ {
		list.Elem = nbt.TagCompound
		list.Items = append(list.Items, defaultBeeRecord())
	}
	return list
}

func (it ItemStack) hasBeeRecords() bool { return it.Bees > 0 || it.BeeData != "" }

// Hive items supply an empty bees component by default. Templates
// preserve an explicit empty addition or removal until instantiation.
func (it *ItemStack) normalizeBees() {
	if it.Bees > 0 || it.BeeData == "" && !it.BeesRemoved {
		return
	}
	if defaultItemComponent(it.ID, beesComponent) {
		it.BeeData = ""
	} else {
		it.BeesRemoved = false
	}
}

func parseBeeRecords(it *ItemStack, tag *snbtTag) string {
	if tag.kind != snbtList {
		return "Not a list: " + snbtCanon(tag)
	}
	var list nbt.List
	orders := beeKeyOrders{}
	var problems []string
	for _, v := range tag.items {
		record, problem := decodeBeeRecord(v)
		if problem != "" {
			problems = append(problems, problem)
			continue
		}
		list.Elem = nbt.TagCompound
		orders.fromTag(record["entity_data"], v.vals["entity_data"])
		list.Items = append(list.Items, record)
	}
	if len(problems) > 0 {
		slices.Reverse(problems)
		return strings.Join(problems, "; ")
	}
	if err := it.setBeeRecords(list, orders); err != nil {
		return err.Error()
	}
	return ""
}

func decodeBeeRecord(tag *snbtTag) (map[string]any, string) {
	if tag.kind != snbtCompound {
		return nil, "Not a map: " + snbtCanon(tag)
	}
	var problems []string
	out := map[string]any{}
	for _, key := range []string{"min_ticks_in_hive", "ticks_in_hive", "entity_data"} {
		field := tag.vals[key]
		if field == nil {
			problems = append(problems, "No key "+key+" in MapLike["+snbtCanon(tag)+"]")
			continue
		}
		if key == "entity_data" {
			entity, problem := itemCustomDataValue(field, false)
			if problem == "" {
				if _, ok := entity["id"]; !ok && field.kind == snbtCompound {
					problem = "Expected 'id' field in " + snbtCanon(field)
				} else {
					problem = normalizeOccupantData(entity)
				}
			}
			if problem != "" {
				problems = append(problems, problem)
			} else {
				out[key] = entity
			}
		} else if n, ok := nbtCodecInt(snbtToValue(field)); ok {
			out[key] = n
		} else {
			problems = append(problems, "Not a number")
		}
	}
	if len(problems) > 0 {
		return nil, strings.Join(problems, "; ")
	}
	return out, ""
}

// The typed data codec accepts any registered entity type. The
// choice of which occupants can leave a hive belongs to the block.
func normalizeOccupantData(data map[string]any) string {
	id, present := data["id"]
	if !present {
		return "Expected 'id' field in " + snbtCompact(data)
	}
	if problem := componentIdentifierFailure(id); problem != "" {
		return problem
	}
	name := componentResourceID(id.(string))
	if _, ok := EntityTypeID(strings.TrimPrefix(name, "minecraft:")); !ok {
		return "Unknown registry key in ResourceKey[minecraft:root / minecraft:entity_type]: " + name
	}
	data["id"] = name
	return ""
}

// Keep only the exceptional packet order. The comparable record snapshot
// remains independent of key order, including on native and JSON reloads.
type beeKeyOrders map[reflect.Value][]string

func (orders beeKeyOrders) remember(fields map[string]any, keys []string) {
	if len(keys) > 1 {
		orders[reflect.ValueOf(fields)] = keys
	}
}

// Stop retaining exited occupants without disturbing the order of stored
// components or the records that stay inside the hive.
func (orders beeKeyOrders) forget(value any) {
	if len(orders) == 0 {
		return
	}
	switch v := value.(type) {
	case map[string]any:
		delete(orders, reflect.ValueOf(v))
		for _, child := range v {
			orders.forget(child)
		}
	case nbt.List:
		for _, child := range v.Items {
			orders.forget(child)
		}
	}
}

func (orders beeKeyOrders) fromTag(value any, tag *snbtTag) {
	if tag == nil {
		return
	}
	if tag.kind == snbtString {
		if _, ok := value.(map[string]any); !ok {
			return
		}
		parsed, _, err := parseSNBTTag(tag.str, 0)
		if err != nil || parsed.kind != snbtCompound {
			return
		}
		tag = parsed
	}
	switch v := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(tag.vals))
		for key, child := range tag.vals {
			keys = append(keys, key)
			orders.fromTag(v[key], child)
		}
		slices.SortFunc(keys, func(a, b string) int { return tag.vals[a].keyPos - tag.vals[b].keyPos })
		orders.remember(v, keys)
	case nbt.List:
		for i, child := range tag.items {
			if i < len(v.Items) {
				orders.fromTag(v.Items[i], child)
			}
		}
	}
}

func (it ItemStack) writeBeeRecords(b *protocol.Buffer) {
	if it.beeWire != "" {
		b.Raw([]byte(it.beeWire))
		return
	}
	writeOccupants(b, it.beeRecords(), nil)
}

// The type travels outside each anonymous compound on the wire.
func writeOccupants(b *protocol.Buffer, list nbt.List, orders beeKeyOrders) {
	keys := func(m map[string]any) []string { return orders[reflect.ValueOf(m)] }
	b.VarInt(int32(len(list.Items)))
	for _, v := range list.Items {
		record := v.(map[string]any)
		entity := record["entity_data"].(map[string]any)
		name := entity["id"].(string)
		id, _ := EntityTypeID(strings.TrimPrefix(name, "minecraft:"))
		b.VarInt(id)
		delete(entity, "id")
		_ = nbt.WriteUnnamedWithOrder(b, entity, keys)
		entity["id"] = name
		b.VarInt(record["ticks_in_hive"].(int32))
		b.VarInt(record["min_ticks_in_hive"].(int32))
	}
}

func readBeeRecords(r *protocol.PacketReader, it *ItemStack) error {
	orders := beeKeyOrders{}
	list, err := readOccupantList(r, orders)
	if err != nil {
		return err
	}
	return it.setBeeRecords(list, orders)
}

func readOccupantList(r *protocol.PacketReader, orders beeKeyOrders) (nbt.List, error) {
	count, err := slotWireCount(r, 1024)
	if err != nil {
		return nbt.List{}, err
	}
	var list nbt.List
	for range count {
		holder, err := r.VarInt()
		if err != nil {
			return nbt.List{}, err
		}
		name, ok := EntityTypeName(holder)
		if !ok {
			return nbt.List{}, fmt.Errorf("slot: invalid occupant type %d", holder)
		}
		var encoded protocol.Buffer
		if err := (&slotProjector{}).nbt(r, &encoded, false, 0); err != nil {
			return nbt.List{}, err
		}
		value, err := nbt.ReadUnnamedWithOrder(bytes.NewReader(encoded.Bytes()), orders.remember)
		if err != nil {
			return nbt.List{}, err
		}
		data, ok := value.(map[string]any)
		if !ok {
			return nbt.List{}, fmt.Errorf("slot: invalid occupant data")
		}
		data["id"] = "minecraft:" + name
		ticks, err := r.VarInt()
		if err != nil {
			return nbt.List{}, err
		}
		minimum, err := r.VarInt()
		if err != nil {
			return nbt.List{}, err
		}
		list.Elem = nbt.TagCompound
		list.Items = append(list.Items, map[string]any{"entity_data": data, "ticks_in_hive": ticks, "min_ticks_in_hive": minimum})
	}
	return list, nil
}

func (it ItemStack) validBeeRecords() bool {
	if it.Bees < 0 || it.Bees > 1024 || it.BeesRemoved && it.hasBeeRecords() {
		return false
	}
	if it.BeeData == "" {
		return true
	}
	list, ok := it.BeeData.compound()["bees"].(nbt.List)
	if !ok || len(list.Items) != int(it.Bees) {
		return false
	}
	for _, v := range list.Items {
		record, _ := v.(map[string]any)
		entity, _ := record["entity_data"].(map[string]any)
		id, _ := entity["id"].(string)
		if _, ok := EntityTypeID(strings.TrimPrefix(id, "minecraft:")); !ok {
			return false
		}
		if _, ok := record["ticks_in_hive"].(int32); !ok {
			return false
		}
		if _, ok := record["min_ticks_in_hive"].(int32); !ok {
			return false
		}
	}
	return true
}
