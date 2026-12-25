package server

// mobInvulnerableTo handles saved invulnerability and the ghast fire
// exception before answering a command or applying the ordinary server
// damage path. Creative bypass belongs to the responsible damage source,
// independently of which player would receive kill credit.
func (s *Server) mobInvulnerableTo(e *Entity, kind string, info *damageInfo) bool {
	if !e.Living {
		return false
	}
	if e.Type == mustEntityType("ghast") && isFireDamageType[kind] && !s.ghastReflectedHit(e, info) {
		return true
	}
	if !e.Invulnerable {
		return false
	}
	if info == nil {
		return s.savedInvulnerabilityBlocks(kind, 0, 0)
	}
	return s.savedInvulnerabilityBlocks(kind, info.cause, info.direct)
}

func (s *Server) savedInvulnerabilityBlocks(kind string, cause, direct int32) bool {
	if damageTypeBypassesInvulnerability(kind) {
		return false
	}
	if cause == 0 {
		cause = direct
	}
	if s == nil {
		return true
	}
	player := s.sessionByEntityID(cause)
	return player == nil || player.mode() != GameModeCreative
}
