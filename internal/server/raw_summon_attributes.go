package server

// Tagged living summons load their attribute instances before Health. Native
// frozen queries distinguish raw bases, permanent modifiers and effective
// values from the dimension refresh consumed by the first admitted frame.
func applyRawLivingSummonAttributes(e *Entity, tag *snbtTag) bool {
	if e == nil || !e.Living || tag == nil {
		return false
	}
	name, _ := EntityTypeName(e.Type)
	cube := isCubeMob(name)
	if cube {
		read := func(k string) any {
			if v := tag.vals[k]; v != nil {
				return snbtToValue(v)
			}
			return nil
		}
		loadCubeFields(e, name, read("Size"), read("wasOnGround"))
		if name == "sulfur_cube" {
			loadSulfurFields(e, read("pickup_timer"), read("fuse"), read("from_bucket"))
		}
	}
	if list := tag.vals["attributes"]; list != nil && list.kind == snbtList {
		applyPackedAttrs(e, snbtToValue(list))
	} else if !cube && name != "wolf" && tag.vals["Health"] == nil {
		return false
	}
	loadedMax := effectiveMobAttributeMaxHealth(e)
	e.Health = loadedMax
	if health, present := nbtFloat(tag.fieldValue("Health")); present {
		e.Health = max(float32(0), min(health, loadedMax))
	}
	e.MaxHealth = effectiveMobAttributeMaxHealth(e)
	return true
}

// Read Health against the supplied maximum before restoring a wild
// wolf's base. A decoded owner keeps the loaded attributes untouched,
// including an empty list. Removing that owner creates the wild entry.
func (e *Entity) finishTamableHealthLoad(name string) {
	wild, ok := tamableWildHealth[name]
	if !ok {
		return
	}
	if e.tamed {
		e.MaxHealth = effectiveMobAttributeMaxHealth(e)
		return
	}
	e.setTamableHealthBase(wild)
}

// An owner tag alone never grants a health increase. A successful
// taming interaction replaces the wild base and preserves modifiers.
// Keep the instance used by the next world tick and save in sync.
func (e *Entity) setTamableHealthBase(base float64) {
	if e.AttrBase == nil {
		e.AttrBase = map[string]float64{}
	}
	e.AttrBase["max_health"] = base
	e.markAttrDirty("max_health")
	e.MaxHealth = effectiveMobAttributeMaxHealth(e)
}

func effectiveMobAttributeMaxHealth(e *Entity) float32 {
	name, _ := EntityTypeName(e.Type)
	base := mobAttrSupplierBase(name, "max_health")
	if value, present := e.AttrBase["max_health"]; present {
		base = value
	}
	return float32(sanitizeAttributeValue("max_health", attrValue(base, e.AttrMods["max_health"])))
}

// A materialized max-health base override reaches its living consumer on an
// admitted frame even with NoAI. Raising the maximum does not itself heal.
func refreshMaterializedMobMaxHealth(e *Entity) {
	if e == nil || !e.Living || e.Dying || e.dragon != nil {
		return
	}
	if name, _ := EntityTypeName(e.Type); name == "player" {
		return
	}
	if _, present := e.AttrBase["max_health"]; !present {
		return
	}
	e.MaxHealth = effectiveMobAttributeMaxHealth(e)
	if e.Health > e.MaxHealth {
		e.Health = e.MaxHealth
		e.MetaDirty = true
	}
}
