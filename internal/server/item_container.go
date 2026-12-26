package server

import (
	"strconv"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// The item template codec bounds count first. Its effective stack
// limit is checked separately after decoding the component patch.
func parseContainerItem(tag *snbtTag) (ItemStack, string) {
	var child ItemStack
	var fields map[string]any
	var name string
	switch value := snbtToValue(tag).(type) {
	case string:
		name = value
	case map[string]any:
		fields = value
		name, _ = value["id"].(string)
	}
	id, known := world.ItemID(strings.TrimPrefix(name, "minecraft:"))
	if !known {
		return child, "Failed to get element " + componentResourceID(name)
	}
	if id == 0 {
		return child, "Failed to parse either. First: Item must not be minecraft:air; Second: Not a string"
	}
	count := int32(1)
	if v, ok := fields["count"]; ok {
		var valid bool
		count, valid = nbtCodecInt(v)
		if !valid {
			return child, "Not a number"
		}
		if count < 1 || count > 99 {
			return child, "Value must be within range [1;99]: " + strconv.Itoa(int(count))
		}
	}
	if components, ok := fields["components"].(map[string]any); ok {
		parts := make([]string, 0, len(components))
		for _, key := range nbt.OrderedKeys(components) {
			part := key
			if !strings.HasPrefix(key, "!") {
				part += "=" + componentSNBT(components[key])
			}
			parts = append(parts, part)
		}
		patch, _, valid := parseItemPatch(strings.Join(parts, ","), 0)
		if !valid {
			return child, "Invalid item components"
		}
		child = patch
	}
	child.ID, child.Count = id, count
	child.normalizeLimits()
	return child, ""
}
