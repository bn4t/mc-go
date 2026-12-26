package server

// ArmorStand public dimensions and flags: Marker has a zero box, no
// environmental motion or ordinary damage, and client flag bit 0x10.
func armorStandIsMarker(e *Entity) bool {
	return e.Type == mustEntityType("armor_stand") && e.ArmorStandMarker
}

// ArmorStand.travel delegates only when hasPhysics: neither Marker nor
// NoGravity. This does not change its normal piston reaction when merely
// NoGravity, or the building and damage rules specific to Marker.
func armorStandSkipsTravel(e *Entity) bool {
	return e.Type == mustEntityType("armor_stand") && (e.ArmorStandMarker || e.NoGravity)
}

func (e *Entity) setStandInvisible(hidden bool) {
	e.livingFlags &^= 0x20
	if hidden {
		e.livingFlags |= 0x20
	}
}

func armorStandSavedFields(e *Entity, m map[string]any) {
	m["Invisible"] = nbtBool(e.livingFlags&0x20 != 0)
	m["Small"] = nbtBool(e.Small)
	m["NoBasePlate"] = nbtBool(e.NoBasePlate)
	m["Pose"] = e.standPose.save()
	m["ShowArms"] = nbtBool(e.ShowArms)
	m["DisabledSlots"] = e.DisabledSlots
	delete(m, "Marker")
	if e.ArmorStandMarker {
		m["Marker"] = nbtBool(true)
	}
}

func armorStandLoadFields(e *Entity, m map[string]any) {
	readArmorStandFields(e, func(k string) any { return m[k] })
}

// Read only the stand's own fields. A rider may carry an entire
// passenger tree in the same tag.
func readArmorStandFields(e *Entity, read func(string) any) {
	e.setStandInvisible(nbtTruth(read("Invisible")))
	e.NoBasePlate = nbtTruth(read("NoBasePlate"))
	e.loadStandPose(read("Pose"))
	e.Small = nbtTruth(read("Small"))
	e.ShowArms = nbtTruth(read("ShowArms"))
	e.ArmorStandMarker = nbtTruth(read("Marker"))
	e.DisabledSlots, _ = nbtInt32(read("DisabledSlots"))
}

// Public Entity.getPistonPushReaction overrides, measured across the registry.
func entityIgnoresPistonPush(e *Entity) bool {
	name, _ := EntityTypeName(e.Type)
	switch name {
	case "interaction", "marker", "ominous_item_spawner":
		return true
	case "armor_stand":
		return e.ArmorStandMarker
	}
	return false
}
