package server

// playerMaxHealth reads canonical bases and modifiers, including active
// Health Boost and explicit edits of its modifier, then narrows like the
// living entity's float maximum-health getter.
func (s *Server) playerMaxHealth(player *playerRecord) float32 {
	if s == nil || s.entities == nil || player == nil {
		return maxHealthOf(nil)
	}
	m := s.entities
	m.mu.RLock()
	defer m.mu.RUnlock()
	return maxHealthOf(m.byID[player.entityID.Load()])
}

func maxHealthOf(e *Entity) float32 {
	base := playerAttrBases["max_health"]
	var mods map[string]attrMod
	if e != nil {
		if value, present := e.AttrBase["max_health"]; present {
			base = value
		}
		mods = e.AttrMods["max_health"]
	}
	return float32(sanitizeAttributeValue("max_health", attrValue(base, mods)))
}

// healPlayer follows living healing: a dead body is not revived, and the
// float sum is clamped against its current effective maximum.
func (sess *Session) healPlayer(amount float32) {
	if sess.health > 0 {
		sess.health = max(float32(0), min(sess.health+amount, sess.server.playerMaxHealth(&sess.playerRecord)))
		sess.healthDirty.Store(true)
	}
}

// Scale and maximum health take effect at the end of the living
// attribute pass. Each active record has its own body and its own
// outputs. There are no hooks or packets here, so iteration order
// between players is immaterial. The simulation owner joins every
// worker before publishing state or allowing another action.
func (s *Server) refreshPlayerAttributesOwned() {
	s.playersMu.RLock()
	players := s.activePlayerRecordsLocked()
	s.playersMu.RUnlock()
	if len(players) == 0 {
		return
	}
	m := s.entities
	m.mu.RLock()
	defer m.mu.RUnlock()
	s.simulationRanges(len(players), 64, func(start, end int) {
		for _, p := range players[start:end] {
			q := p.java
			if q != nil && !q.gameplayTickReady() {
				continue
			}
			body := m.byID[p.entityID.Load()]
			p.collisionScale = effectiveScaleOf(body)
			// Presence-only avatars have dimensions but no survival state.
			if q != nil {
				if limit := maxHealthOf(body); q.health > limit {
					q.health = limit
					q.healthDirty.Store(true)
				}
			}
		}
	})
}
