package server

// commandSourceEyeHeight reads the current executor's modeled eye offset.
// Player dimensions use their cached effective scale, not live dirty attributes.
func (s *Server) commandSourceEyeHeight(entity *dataEntity) float64 {
	if entity == nil {
		return 0
	}
	if player := entity.sess; player != nil {
		return s.playerEyeHeight(player)
	}
	return mobEyeOffset(entity.mob)
}

func mobEyeOffset(e *Entity) float64 {
	name, _ := EntityTypeName(e.Type)
	if name == "armor_stand" {
		if e.ArmorStandMarker {
			return 0
		}
		if e.Small {
			return float64(float32(.9875))
		}
	}
	// Interaction runtime dimensions and unmodeled pose/size overrides remain
	// outside the registry baseline projected here.
	eye := commandTypeEyes[name]
	if isCubeMob(name) {
		return float64(eye * float32(cubeSizeOf(e)))
	}
	if e.Baby {
		if value, ok := commandBabyEyes[name]; ok {
			eye = value
		} else {
			eye *= .5
		}
	}
	return float64(eye)
}
