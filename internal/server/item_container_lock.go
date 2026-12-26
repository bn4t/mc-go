package server

import (
	"fmt"
	"strings"

	"mc-go/internal/nbt"
)

func commandContainerLoot(tag *snbtTag) (string, int64, string) {
	if tag.kind != snbtCompound {
		return "", 0, "Not a map: " + snbtCanon(tag)
	}
	table := tag.vals["loot_table"]
	if table == nil {
		return "", 0, "No key loot_table in MapLike[" + snbtCanon(tag) + "]"
	}
	if problem := componentIdentifierFailure(snbtToValue(table)); problem != "" {
		return "", 0, problem
	}
	var seed int64
	if value := tag.vals["seed"]; value != nil {
		var ok bool
		seed, ok = nbtCodecLong(snbtToValue(value))
		if !ok {
			return "", 0, "Not a number"
		}
	}
	return componentResourceID(table.str), seed, ""
}

// Native block data can recover a partial predicate. An item command
// must reject invalid fields before it changes the destination stack.
func (s *Server) commandContainerLock(tag *snbtTag) (itemCustomData, string) {
	if tag.kind != snbtCompound {
		return "", "Not a map: " + snbtCanon(tag)
	}
	if items := tag.vals["items"]; items != nil {
		if problem := s.lockItemProblem(items); problem != "" {
			return "", problem
		}
	}
	if problem := lockRangeProblem(tag.vals["count"]); problem != "" {
		return "", problem
	}
	for _, group := range []string{"components", "predicates"} {
		if values := tag.vals[group]; values != nil {
			if problem := lockGroupProblem(group, values); problem != "" {
				return "", problem
			}
		}
	}
	fields, _ := snbtToValue(tag).(map[string]any)
	result, err := newContainerLockData(s.decodeContainerLock(fields))
	if err != nil {
		return "", err.Error()
	}
	return result, ""
}

func (s *Server) lockItemProblem(tag *snbtTag) string {
	domain := builtinDomain(ProtocolVersion, itemTagRegistry)
	lookup := func(entry *snbtTag) string {
		if problem := componentIdentifierFailure(snbtToValue(entry)); problem != "" {
			return problem
		}
		name := componentResourceID(entry.str)
		if _, ok := domain.byName[name]; !ok {
			return "Failed to get element " + name
		}
		return ""
	}
	if tag.kind == snbtList {
		for _, item := range tag.items {
			if problem := lookup(item); problem != "" {
				return problem
			}
		}
		return ""
	}
	tagProblem := "Not a string"
	if tag.kind == snbtString {
		tagProblem = "Not a tag id"
		if name, ok := strings.CutPrefix(tag.str, "#"); ok {
			tagProblem = componentIdentifierFailure(name)
			if tagProblem == "" {
				id := componentResourceID(name)
				if _, found := s.lockTagMembers(id); !found {
					return "Missing tag: '" + id + "' in 'minecraft:item'"
				}
				return ""
			}
		}
	}
	if problem := lookup(tag); problem != "" {
		return "Failed to parse either. First: " + tagProblem + "; Second: Failed to parse either. First: Not a list: " + snbtCanon(tag) + "; Second: " + problem
	}
	return ""
}

func lockRangeProblem(tag *snbtTag) string {
	if tag == nil {
		return ""
	}
	if tag.kind != snbtCompound {
		if _, ok := nbtCodecInt(snbtToValue(tag)); !ok {
			return "Failed to parse either. First: Not a map: " + snbtCanon(tag) + "; Second: Not a number"
		}
		return ""
	}
	var bounds [2]int32
	for i, key := range []string{"min", "max"} {
		if raw := tag.vals[key]; raw != nil {
			n, ok := nbtCodecInt(snbtToValue(raw))
			if !ok {
				return "Not a number"
			}
			bounds[i] = n
		}
	}
	if tag.vals["min"] != nil && tag.vals["max"] != nil && bounds[0] > bounds[1] {
		return fmt.Sprintf("Swapped bounds in range: Optional[%d] is higher than Optional[%d]", bounds[0], bounds[1])
	}
	return ""
}

func lockGroupProblem(group string, tag *snbtTag) string {
	if tag.kind != snbtCompound {
		return "Not a map: " + snbtCanon(tag)
	}
	data, _ := snbtToValue(tag).(map[string]any)
	for _, key := range nbt.OrderedKeys(data) {
		if problem := lockFieldProblem(group, key, tag.vals[key]); problem != "" {
			return problem + " missed input: " + snbtCanon(&snbtTag{kind: snbtCompound, vals: map[string]*snbtTag{key: tag.vals[key]}})
		}
	}
	return ""
}

func lockFieldProblem(group, key string, tag *snbtTag) string {
	const types = "minecraft:data_component_type"
	const tests = "minecraft:data_component_predicate_type"
	name := componentResourceID(key)
	_, component := builtinDomain(ProtocolVersion, types).byName[name]
	_, predicate := builtinDomain(ProtocolVersion, tests).byName[name]
	if !component && (group != "predicates" || !predicate) {
		message := "Unknown registry key in ResourceKey[minecraft:root / " + types + "]: " + name
		if group == "predicates" {
			message = "Failed to parse either. First: Unknown registry key in ResourceKey[minecraft:root / " + tests + "]: " + name + "; Second: " + message
		}
		return message + "; " + message
	}
	if name == itemCustomDataComponent {
		_, problem := itemCustomDataValue(tag, group == "predicates")
		return problem
	}
	if group == "predicates" && !predicate {
		if tag.kind != snbtCompound {
			return "Not a map: " + snbtCanon(tag)
		}
		return ""
	}
	if group == "predicates" {
		if name == "minecraft:damage" {
			if tag.kind != snbtCompound {
				return "Not a map: " + snbtCanon(tag)
			}
			for _, key := range []string{"damage", "durability"} {
				if problem := lockRangeProblem(tag.vals[key]); problem != "" {
					return problem
				}
			}
		}
		return ""
	}
	switch name {
	case "minecraft:damage", "minecraft:max_stack_size", "minecraft:max_damage", "minecraft:unbreakable":
		var stack ItemStack
		return stack.setItemLimit(strings.TrimPrefix(name, "minecraft:"), tag)
	case "minecraft:custom_name", "minecraft:item_name":
		if tag.kind != snbtCompound && tag.kind != snbtString && tag.kind != snbtList {
			text := snbtCanon(tag)
			return "Failed to parse either. First: Failed to parse either. First: Not a string; Second: Not a list: " + text + "; Second: Not a map: " + text
		}
		if failure := componentInvalid(snbtToValue(tag)); failure != nil {
			if failure.message != "" {
				return failure.message
			}
			if !failure.codec {
				return "List must have contents"
			}
		}
		if tag.kind == snbtCompound && len(tag.vals) == 0 {
			return "Failed to parse either. First: Failed to parse either. First: Not a string; Second: Not a list: {}; Second: No matching codec found"
		}
	}
	return ""
}
