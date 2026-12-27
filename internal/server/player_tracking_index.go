package server

// Keep the generic live-position path for registrations without a
// Java owner. A neutral avatar uses its stored pose like a mob.
func (m *Manager) unboundTracking(dst []*Entity) ([]*Entity, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, e := range m.unbound {
		if e.Type == EntityTypePlayer && !e.presenceOnly {
			return nil, false
		}
		dst = append(dst, e)
	}
	return dst, true
}

// Movement may change both who sees the player and whom they see.
// Use the largest allowed radius as a broad phase. The ordinary pairing
// tests still use each receiver's negotiated radius, the tracking range
// and the delivered columns. Refresh the moving body first.
func (s *Server) refreshIndexedPairs(sess *Session, body *Entity) bool {
	var localObjects [16]*Entity
	objects, ok := s.entities.unboundTracking(localObjects[:0])
	if !ok {
		return false
	}
	x, y, z, _, _, _ := sess.Pos()
	span := float64(16 * s.currentViewDistance())
	var localPeers [64]*Session
	peers := s.sessions.nearby(x, z, span, body.ID, localPeers[:0])
	target := body
	if x != body.X || y != body.Y || z != body.Z {
		live := *body
		live.X, live.Y, live.Z = x, y, z
		target = &live
	}
	for _, viewer := range peers {
		if viewer != sess {
			s.evalPair(viewer, target)
		}
	}

	// A teleport or a view-distance decrease can leave a previously
	// tracked body outside every visited cell. Retire those links too.
	var previous [32]int32
	ids := previous[:0]
	sess.trackMu.Lock()
	for id := range sess.trackedEnts {
		ids = append(ids, id)
	}
	sess.trackMu.Unlock()
	for _, id := range ids {
		if e, ok := s.entities.GetPtr(id); ok && e.javaPlayer != nil {
			px, _, pz, _, _, _ := e.javaPlayer.Pos()
			if px < x-span || px > x+span || pz < z-span || pz > z+span {
				s.unpairEnt(sess, id)
			}
		}
	}

	for _, player := range peers {
		if player == sess {
			continue
		}
		e, ok := s.entities.GetPtr(player.entityID.Load())
		if !ok || e.javaPlayer != player {
			continue
		}
		px, py, pz, _, _, _ := player.Pos()
		if !sess.canRefreshPair(e.ID, px, pz) {
			continue
		}
		s.evalLivePair(sess, e, px, py, pz)
	}
	for _, e := range objects {
		if sess.canRefreshPair(e.ID, e.X, e.Z) {
			s.evalPair(sess, e)
		}
	}
	return true
}

func (sess *Session) canRefreshPair(id int32, x, z float64) bool {
	old := sess.beforeTeleportColumns
	if old == nil {
		return true
	}
	cx, cz := chunkCenterAt(x, z)
	return old[[2]int{cx, cz}] || sess.tracksEntity(id)
}

// Only a new pairing needs a detached player body for sendEntityTo.
// Reading the live pose must never consume the shared tracker baseline.
func (s *Server) evalLivePair(viewer *Session, body *Entity, x, y, z float64) {
	tracked := viewer.tracksEntity(body.ID)
	if !s.pairableAt(viewer, body, x, z) {
		if tracked {
			s.unpairEnt(viewer, body.ID)
		}
		return
	}
	if !tracked {
		live := *body
		live.X, live.Y, live.Z = x, y, z
		s.pairEnt(viewer, &live)
	}
}
