package server

import "mc-go/internal/world"

const compGlider = 34

// The unit component has no payload. Keep an override only when its
// presence differs from the item's prototype.
type gliderPatch uint8

const (
	gliderAdded gliderPatch = iota + 1
	gliderRemoved
)

func (it *ItemStack) normalizeGlider() {
	if it.Glider != 0 && (it.Glider == gliderAdded) == (it.ID == world.ItemIDs["elytra"]) {
		it.Glider = 0
	}
}

func (p gliderPatch) addToComponents(m map[string]any) {
	switch p {
	case gliderAdded:
		m["minecraft:glider"] = map[string]any{}
	case gliderRemoved:
		m["!minecraft:glider"] = map[string]any{}
	}
}

func (it *ItemStack) canGlideIn(slot string) bool {
	if it.Empty() || it.Glider == gliderRemoved || it.Glider == 0 && it.ID != world.ItemIDs["elytra"] {
		return false
	}
	spec, ok := it.equipment()
	if !ok || spec.Slot != slot {
		return false
	}
	name, _ := itemNameOf(it.ID)
	limit, wears := damageableItems[name]
	return !wears || it.Damage < limit-1
}
