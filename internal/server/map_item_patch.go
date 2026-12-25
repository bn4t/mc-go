package server

import (
	"math"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// The target stays on the stack. Two copies can point to the same
// saved map and still have different names or decorations.
type mapItemPatch struct {
	Color       int32          `json:"color,omitempty"`
	ColorSet    bool           `json:"color_set,omitempty"`
	Decorations itemCustomData `json:"decorations,omitempty"`
	Translation string         `json:"translation,omitempty"`
}

// An empty decoration map is the filled map's default and therefore
// contributes no patch. A zero color is a distinct, present value.
func (it *ItemStack) normalizeMapDecorations() {
	if it.MapPatch.Decorations != "" && it.ID == world.ItemIDs["filled_map"] {
		if keys := it.MapPatch.Decorations.compound(); keys != nil && len(keys) == 0 {
			it.MapPatch.Decorations = ""
		}
	}
}

func mapTranslation(v any) (string, bool) {
	obj, _ := v.(map[string]any)
	key, _ := obj["translate"].(string)
	return key, len(obj) == 1 && strings.HasPrefix(key, "filled_map.") && len(key) > len("filled_map.")
}

// Decode the map decoration codec, including the exact numeric widths
// written back to a slot, entity query or saved inventory.
func mapDecorations(v any) (itemCustomData, bool) {
	obj, ok := v.(map[string]any)
	registry := builtinDomain(ProtocolVersion, "minecraft:map_decoration_type")
	if !ok || registry == nil {
		return "", false
	}
	out := make(map[string]any, len(obj))
	for id, value := range obj {
		entry, _ := value.(map[string]any)
		kind, _ := entry["type"].(string)
		kind = normalizeID(kind)
		_, known := registry.byName[kind]
		x, xOK := nbtDouble(entry["x"])
		z, zOK := nbtDouble(entry["z"])
		rotation, rOK := nbtFloat(entry["rotation"])
		if !known || !xOK || !zOK || !rOK || math.IsNaN(x) || math.IsNaN(z) || math.IsNaN(float64(rotation)) || math.IsInf(x, 0) || math.IsInf(z, 0) || math.IsInf(float64(rotation), 0) {
			return "", false
		}
		out[id] = map[string]any{"type": kind, "x": x, "z": z, "rotation": rotation}
	}
	data, err := newItemCustomData(out)
	return data, err == nil
}

func (p mapItemPatch) count() int32 {
	var n int32
	if p.Decorations != "" {
		n++
	}
	if p.ColorSet {
		n++
	}
	if p.Translation != "" {
		n++
	}
	return n
}

func (p mapItemPatch) write(b *protocol.Buffer) {
	if p.Decorations != "" {
		b.VarInt(compMapDecorations)
		b.Raw(p.Decorations.wire())
	}
	if p.ColorSet {
		b.VarInt(compMapColor)
		b.Int(p.Color)
	}
	if p.Translation != "" {
		b.VarInt(compItemName)
		_ = nbt.WriteUnnamed(b, map[string]any{"translate": p.Translation})
	}
}

func (p mapItemPatch) save(components map[string]any) {
	if p.Decorations != "" {
		components["minecraft:map_decorations"] = p.Decorations.compound()
	}
	if p.ColorSet {
		components["minecraft:map_color"] = p.Color
	}
	if p.Translation != "" {
		components["minecraft:item_name"] = map[string]any{"translate": p.Translation}
	}
}
