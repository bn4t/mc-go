package server

import "reflect"

// Player queries build a temporary save tree. Associate each components
// compound with its own insertion order for ties in Java's map iteration.
// Paths may select that map directly or through a containing list. Map
// identity keeps two equal patches with different key orders distinct.
type queryItemOrders map[reflect.Value][]string

func (o queryItemOrders) item(it ItemStack, tag map[string]any) map[string]any {
	if o == nil || it.patchOrder == "" {
		return tag
	}
	values, _ := tag["components"].(map[string]any)
	if len(values) < 2 {
		return tag
	}
	names := builtinDomain(ProtocolVersion, "minecraft:data_component_type").names
	seq := make([]string, 0, len(values))
	for i := 0; i < len(it.patchOrder); i++ {
		id := int(it.patchOrder[i])
		if id >= len(names) {
			continue
		}
		name := names[id]
		if _, ok := values[name]; !ok {
			name = "!" + name
			if _, ok := values[name]; !ok {
				continue
			}
		}
		seq = append(seq, name)
	}
	if len(seq) > 0 {
		o[reflect.ValueOf(values)] = seq
	}
	return tag
}

func (o queryItemOrders) keys(t map[string]any) []string {
	if len(o) == 0 {
		return nil
	}
	return o[reflect.ValueOf(t)]
}
