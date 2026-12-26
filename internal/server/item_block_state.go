package server

import (
	"encoding/json"
	"slices"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

const blockStateComponent = "minecraft:block_state"

// The prototype has one property on each of these items. A patch
// replaces the entire map, even when the replacement is empty.
func blockStatePrototype(name string) (key, value string) {
	switch {
	case name == "light":
		return "level", "15"
	case name == "test_block":
		return "mode", "start"
	case name == "bee_nest" || name == "beehive":
		return "honey_level", "0"
	case strings.HasSuffix(name, "copper_golem_statue"):
		return "copper_golem_pose", "standing"
	}
	return "", ""
}

func (it *ItemStack) normalizeBlockState() {
	if it.BlockState == "" {
		if it.BlockStateRemoved && !defaultItemComponent(it.ID, blockStateComponent) {
			it.BlockStateRemoved = false
		}
		return
	}
	it.BlockStateRemoved = false
	name, _ := world.ItemName(it.ID)
	if key, value := blockStatePrototype(name); key != "" && it.BlockState == key+"="+value {
		it.BlockState, it.stateWire = "", ""
	}
}

// Retain the simple key=value form used in existing saves. JSON
// distinguishes an empty map and keeps punctuation in literal strings
// from adding properties during placement. Both forms compare by value.
func blockStateString(props map[string]any) string {
	parts := make([]string, 0, len(props))
	for k, v := range props {
		s := v.(string)
		if strings.HasPrefix(k, "{") || strings.ContainsAny(k, ",=") || strings.Contains(s, ",") {
			raw, _ := json.Marshal(props)
			return string(raw)
		}
		parts = append(parts, k+"="+s)
	}
	if len(parts) == 0 {
		return "{}"
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

func (it ItemStack) blockStateProperties() map[string]any {
	m := make(map[string]any)
	if strings.HasPrefix(it.BlockState, "{") {
		if err := json.Unmarshal([]byte(it.BlockState), &m); err != nil {
			return nil
		}
		for _, v := range m {
			if _, ok := v.(string); !ok {
				return nil
			}
		}
	} else if it.BlockState != "" {
		for kv := range strings.SplitSeq(it.BlockState, ",") {
			key, value, ok := strings.Cut(kv, "=")
			if !ok {
				return nil
			}
			m[key] = value
		}
	}
	return m
}

func (it *ItemStack) setBlockState(props map[string]any, keys []string) {
	it.BlockState = blockStateString(props)
	it.BlockStateRemoved = false
	it.stateWire = ""
	if len(keys) > 1 && !slices.Equal(keys, nbt.OrderedKeys(props)) {
		var buf protocol.Buffer
		writeStateProperties(&buf, props, keys)
		it.stateWire = string(buf.Bytes())
	}
}

// The SNBT reader reports an empty property after the value. A
// more specific unfinished literal at the same offset takes priority.
func emptyPropertyKey(input string, value *snbtTag) *snbtError {
	raw := strings.TrimSpace(input[value.keyPos:value.end])
	if strings.EqualFold(strings.TrimLeft(raw, "+-"), "0b") {
		return &snbtError{key: "snbt.parser.expected_binary_numeral", pos: value.end}
	}
	if value.kind == snbtString && !value.quoted {
		return snbtLit(value.end, "(")
	}
	if value.numWant != "" && value.numWant != "," {
		return snbtLit(value.end, value.numWant)
	}
	return &snbtError{key: "snbt.parser.empty_key", pos: value.end}
}

func (it *ItemStack) parseBlockState(tag *snbtTag) string {
	if tag.kind != snbtCompound {
		return "Not a map: " + snbtCanon(tag)
	}
	props := make(map[string]any, len(tag.vals))
	var keys []string
	bad := make(map[string]*snbtTag)
	for k, v := range tag.vals {
		if v.kind != snbtString {
			bad[k] = v
			continue
		}
		props[k] = v.str
		keys = append(keys, k)
	}
	if len(bad) > 0 {
		return strings.Repeat("Not a string; ", len(bad)-1) + "Not a string missed input: " + snbtCanon(&snbtTag{kind: snbtCompound, vals: bad})
	}
	// The SNBT compound enumerates buckets, then keys in the order
	// they first appeared. Overwriting a key leaves its position intact.
	slices.SortFunc(keys, func(a, b string) int { return tag.vals[a].keyPos - tag.vals[b].keyPos })
	it.setBlockState(props, nbt.OrderedKeysSeq(props, keys))
	return ""
}

func (it ItemStack) writeBlockState(b *protocol.Buffer) {
	if it.stateWire != "" {
		b.Raw([]byte(it.stateWire))
		return
	}
	props := it.blockStateProperties()
	writeStateProperties(b, props, nbt.OrderedKeys(props))
}

func writeStateProperties(b *protocol.Buffer, props map[string]any, keys []string) {
	b.VarInt(int32(len(keys)))
	for _, k := range keys {
		b.String(k)
		b.String(props[k].(string))
	}
}

func (it *ItemStack) readBlockState(r *protocol.PacketReader) error {
	count, err := slotWireCount(r, 128)
	if err != nil {
		return err
	}
	props := make(map[string]any, count)
	keys := make([]string, 0, count)
	for range count {
		key, err := readJavaString(r, 32767)
		if err != nil {
			return err
		}
		val, err := readJavaString(r, 32767)
		if err != nil {
			return err
		}
		if _, found := props[key]; !found {
			keys = append(keys, key)
		}
		props[key] = val
	}
	it.setBlockState(props, keys)
	return nil
}
