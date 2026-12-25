package server

// A command can populate a saddle slot without making the mount
// saddled. Check the stack's effective component even on occupied slots.
// Age and taming affect menu placement and riding separately.
func (e *Entity) hasValidSaddle() bool {
	return e.acceptsEquipment("saddle", e.SaddleItem)
}

func (e *Entity) acceptsEquipment(slot string, it ItemStack) bool {
	if it.Empty() {
		return false
	}
	spec, ok := it.equipment()
	if !ok || spec.Slot != slot {
		return false
	}
	kind, _ := EntityTypeName(e.Type)
	return spec.allows(kind)
}
