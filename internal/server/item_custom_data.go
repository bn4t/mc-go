package server

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
)

const itemCustomDataComponent = "minecraft:custom_data"

// itemCustomData keeps the compound comparable and safe to store in JSON.
// An encoded empty compound still represents a present component.
type itemCustomData string

func newItemCustomData(compound map[string]any) (itemCustomData, error) {
	return orderedItemCustomData(compound, nil)
}

// Component text precedes style flags when their NBT keys collide.
func newContainerLockData(fields map[string]any) (itemCustomData, error) {
	return orderedItemCustomData(fields, nameComponentSeq)
}

func orderedItemCustomData(compound map[string]any, order []string) (itemCustomData, error) {
	var body bytes.Buffer
	if err := nbt.WriteUnnamedSeq(&body, compound, order); err != nil {
		return "", err
	}
	return itemCustomData(base64.StdEncoding.EncodeToString(body.Bytes())), nil
}

func (data itemCustomData) wire() []byte {
	if data == "" {
		return nil
	}
	body, err := base64.StdEncoding.DecodeString(string(data))
	if err != nil || len(body) < 2 || body[0] != nbt.TagCompound {
		return nil
	}
	return body
}

func (data itemCustomData) compound() map[string]any {
	body := data.wire()
	if body == nil {
		return nil
	}
	value, err := nbt.ReadUnnamed(bytes.NewReader(body))
	if err != nil {
		return nil
	}
	compound, _ := value.(map[string]any)
	return compound
}

// Keep only the exceptional packet order. The comparable record snapshot
// remains independent of key order, including on native and JSON reloads.
type compoundKeyOrders map[reflect.Value][]string

func (orders compoundKeyOrders) remember(fields map[string]any, keys []string) {
	if len(keys) > 1 {
		orders[reflect.ValueOf(fields)] = keys
	}
}

// Stop retaining exited occupants without disturbing the order of stored
// components or the records that stay inside the hive.
func (orders compoundKeyOrders) forget(value any) {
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

func (orders compoundKeyOrders) fromTag(value any, tag *snbtTag) {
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

func (orders compoundKeyOrders) keys(m map[string]any) []string { return orders[reflect.ValueOf(m)] }

func (it *ItemStack) setCustomData(data map[string]any, orders compoundKeyOrders) error {
	value, err := newItemCustomData(data)
	if err != nil {
		return err
	}
	it.CustomData, it.customWire = value, ""
	if len(orders) > 0 {
		var ordered bytes.Buffer
		if err := nbt.WriteUnnamedWithOrder(&ordered, data, orders.keys); err != nil {
			return err
		}
		if !bytes.Equal(ordered.Bytes(), value.wire()) {
			it.customWire = ordered.String()
		}
	}
	return nil
}

func (it *ItemStack) readCustomData(r *protocol.PacketReader) error {
	var raw protocol.Buffer
	if err := (&slotProjector{}).nbt(r, &raw, false, 0); err != nil {
		return err
	}
	orders := compoundKeyOrders{}
	value, err := nbt.ReadUnnamedWithOrder(bytes.NewReader(raw.Bytes()), orders.remember)
	if err != nil {
		return err
	}
	fields, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("slot: custom data is not a compound")
	}
	return it.setCustomData(fields, orders)
}

// itemCustomDataValue accepts either a compound or a string containing SNBT.
// The component codec tries the compound first and the predicate tries the
// string first, which affects the order of the errors.
func itemCustomDataValue(tag *snbtTag, predicate bool) (map[string]any, string) {
	if tag.kind == snbtCompound {
		return snbtToValue(tag).(map[string]any), ""
	}
	compoundError := "Not a compound tag: " + snbtCompact(snbtToValue(tag))
	stringError := "Not a string"
	if tag.kind == snbtString {
		parsed, end, err := parseSNBTTag(tag.str, 0)
		switch {
		case err != nil:
			stringError = itemCustomDataSyntaxError(translatePlain(err.key, err.with), tag.str, err.pos)
		case snbtSkipWhitespace(tag.str, end) != len(tag.str):
			pos := snbtSkipWhitespace(tag.str, end)
			stringError = itemCustomDataSyntaxError("Unexpected trailing data", tag.str, pos)
		case parsed.kind != snbtCompound:
			stringError = "Expected compound tag, got " + snbtCompact(snbtToValue(parsed))
		default:
			return snbtToValue(parsed).(map[string]any), ""
		}
	}
	if predicate {
		compoundError, stringError = stringError, compoundError
	}
	return nil, "Failed to parse either. First: " + compoundError + "; Second: " + stringError
}

func itemCustomDataSyntaxError(reason, source string, pos int) string {
	units := nbt.UTF16Units(source[:min(pos, len(source))])
	prefix := nbt.StringFromUTF16(units)
	if len(units) > 10 {
		prefix = "..." + nbt.StringFromUTF16(units[len(units)-10:])
	}
	return fmt.Sprintf("%s at position %d: %s<--[HERE]", reason, len(units), prefix)
}

type itemCustomDataTest struct {
	negated bool
	exact   itemCustomData
	subset  map[string]any
}

func (test itemCustomDataTest) matches(data itemCustomData) bool {
	matches := data != ""
	if test.subset != nil {
		matches = nbtSubset(data.compound(), test.subset)
	} else if test.exact != "" {
		matches = data == test.exact
	}
	return matches != test.negated
}

func parseItemCustomDataTest(part string, token, offset int) (itemCustomDataTest, bool, *reply) {
	var test itemCustomDataTest
	op := strings.IndexAny(part, "=~")
	name := part
	if op >= 0 {
		name = strings.TrimSpace(part[:op])
	}
	test.negated = strings.HasPrefix(name, "!")
	if strings.TrimPrefix(strings.TrimPrefix(name, "!"), "minecraft:") != "custom_data" {
		return test, false, nil
	}
	if op < 0 {
		return test, true, nil
	}
	start := snbtSkipWhitespace(part, op+1)
	tag, end, parseError := parseSNBTTag(part, start)
	if parseError != nil {
		return test, true, errp(errTokenOff(parseError.key, token, offset+parseError.pos, parseError.with...))
	}
	if snbtSkipWhitespace(part, end) != len(part) {
		return test, true, errp(errTokenOff("command.unknown.argument", token, offset+end))
	}
	subset := part[op] == '~'
	compound, problem := itemCustomDataValue(tag, subset)
	if problem != "" {
		key := "arguments.item.component.malformed"
		if subset {
			key = "arguments.item.predicate.malformed"
		}
		return test, true, errp(errTokenOff(key, token, offset+end, itemCustomDataComponent, problem))
	}
	if subset {
		test.subset = compound
	} else {
		data, err := newItemCustomData(compound)
		if err != nil {
			return test, true, errp(errTokenOff("arguments.item.component.malformed", token, offset+end, itemCustomDataComponent, err.Error()))
		}
		test.exact = data
	}
	return test, true, nil
}
