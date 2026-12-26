package server

import (
	"maps"
	"slices"
	"strings"

	"mc-go/internal/world"
)

// A named state starts at the default for the block. A malformed
// property leaves only that property at its default, even when other
// properties in the same compound are valid.
func readEntityBlockState(value any) (world.Block, bool) {
	tag, _ := value.(map[string]any)
	name, _ := tag["Name"].(string)
	state, ok := world.BlockStateOf(strings.TrimPrefix(name, "minecraft:"), nil)
	if !ok {
		return world.Air, false
	}
	props, _ := tag["Properties"].(map[string]any)
	for key, v := range props {
		if text, ok := v.(string); ok {
			if next, ok := world.WithProperty(state, key, text); ok {
				state = next
			}
		}
	}
	return state, true
}

func saveEntityBlockState(state world.Block) map[string]any {
	name, props, _ := world.DescribeState(state)
	tag := map[string]any{"Name": "minecraft:" + name}
	if len(props) > 0 {
		fields := make(map[string]any, len(props))
		for key, text := range props {
			fields[key] = text
		}
		tag["Properties"] = fields
	}
	return tag
}

// Only ties within a compound's hash buckets are affected. State
// properties have the reverse of the sorted property name order.
var entityStateSeq = []string{"Name", "Properties"}

func statePropertiesSeq(properties map[string]any) []string {
	keys := slices.Sorted(maps.Keys(properties))
	slices.Reverse(keys)
	return keys
}
