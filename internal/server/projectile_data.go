package server

// Thrown objects, fireballs and guided shots share this save data.
// Arrows, tridents and fireworks have their own loading paths.
func usesProjectileFlight(name string) bool {
	return summonThrownNames[name] || hurtingProjectileTypes[name] || name == "shulker_bullet"
}

// Keep a saved owner even if its chunk has not loaded yet. Only a
// resolved entity has an ID for the spawn packet and damage event.
func (s *Server) loadProjectileFlight(e *Entity, save map[string]any) {
	e.ProjOwner, e.HasProjOwner = numericEntityUUID(save["Owner"])
	e.arrowShooter = 0
	s.resolveProjectileOwner(e)
	// Numeric flags narrow through a floored signed byte.
	e.LeftOwner = int8(itemSavedShort(save["LeftOwner"], 0)) != 0
	e.HasBeenShot = int8(itemSavedShort(save["HasBeenShot"], 0)) != 0
	if e.Type == mustEntityType("wither_skull") {
		if danger := int8(itemSavedShort(save["dangerous"], 0)) != 0; danger != e.Dangerous {
			e.Dangerous = danger
			e.MetaDirty = true
		}
	}
}

func (s *Server) resolveProjectileOwner(e *Entity) {
	if e.HasProjOwner {
		if owner, ok := s.entities.GetPtr(e.arrowShooter); !ok || owner.UUID != e.ProjOwner {
			e.arrowShooter = s.entityIDByUUID(e.ProjOwner)
		}
	}
	e.Data = e.arrowShooter
}

// A minecart or another nonliving entity may appear in the spawn
// packet. Only a living owner can supply damage credit for a blast,
// wither skull, shulker bullet or llama spit.
func (s *Server) livingProjectileOwner(e *Entity) (*Session, *Entity) {
	if e.arrowShooter <= 0 {
		return nil, nil
	}
	if p := s.sessionByEntityID(e.arrowShooter); p != nil && p.dimName() == e.Dim {
		return p, nil
	}
	if m, ok := s.entities.GetPtr(e.arrowShooter); ok && m.Living && m.Dim == e.Dim && !m.Dormant {
		return nil, m
	}
	return nil, nil
}
