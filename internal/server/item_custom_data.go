package server

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"

	"mc-go/internal/nbt"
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
