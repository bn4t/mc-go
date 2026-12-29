package server

func isCubeMob(name string) bool {
	return name == "slime" || name == "magma_cube" || name == "sulfur_cube"
}

// The saved Size is zero-based. Add one in signed NBT int precision
// before clamping, including at the positive overflow boundary.
func loadCubeFields(e *Entity, name string, size, ground any) {
	encoded, _ := numericNBTElement[int32](size)
	e.CubeWasGround = entityGroundFlag(ground)
	setCubeSize(e, name, encoded+1)
}

// Size supplies the starting attribute instances. A subsequent load
// of an explicit attribute list may replace any of these bases.
func setCubeSize(e *Entity, name string, size int32) {
	size = max(1, min(127, size))
	if cubeSizeOf(e) != size {
		e.MetaDirty = true
	}
	e.CubeSize = size
	if e.AttrBase == nil {
		e.AttrBase = map[string]float64{}
	}
	set := func(key string, v float64) {
		old, ok := e.AttrBase[key]
		if !ok || old != v {
			e.markAttrDirty(key)
		} else {
			e.markAttrTouched(key)
		}
		e.AttrBase[key] = v
	}
	if name == "sulfur_cube" {
		set("max_health", float64(size*4))
	} else {
		set("max_health", float64(size*size))
		set("attack_damage", float64(size))
		if name == "magma_cube" {
			set("armor", float64(3*size))
		}
	}
	set("movement_speed", float64(float32(.2)+float32(float32(.1)*float32(size))))
	e.MaxHealth = effectiveMobAttributeMaxHealth(e)
}

func growSulfurCube(e *Entity) {
	setCubeSize(e, "sulfur_cube", 2)
	e.Health = e.MaxHealth
}
