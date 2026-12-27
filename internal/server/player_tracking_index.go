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
	distance := s.currentViewDistance()
	span := float64(16 * distance)
	var localPeers [32]trackingNeighbor
	var previous [32]int32
	peers, ids := s.sessions.trackingNeighbors(sess, x, z, span, body.ID, localPeers[:0], previous[:0])
	cx, cz := chunkCenterAt(x, z)
	livePose := x != body.X || y != body.Y || z != body.Z
	for _, peer := range peers {
		viewer := peer.q
		vx, vz := chunkCenterAt(peer.pos[0], peer.pos[2])
		if !s.canObserveBody(viewer, body, vx, vz, cx, cz, peer.distance2, viewer.viewRadius(distance)) {
			if peer.seesMover {
				s.unpairEnt(viewer, body.ID)
			}
			continue
		}
		if !peer.seesMover {
			if livePose {
				s.pairLivePlayer(viewer, body, x, y, z)
			} else {
				s.pairEnt(viewer, body)
			}
		}
	}

	// Retire far subjects too. Recheck a missing or replaced binding
	// against its live body before removing a pairing.
	for _, id := range ids {
		if e, ok := s.entities.GetPtr(id); ok && e.javaPlayer != nil {
			px, _, pz, _, _, _ := e.javaPlayer.Pos()
			dx, dz := x-px, z-pz
			if dx*dx+dz*dz > span*span {
				s.unpairEnt(sess, id)
			}
		}
	}
	radius := sess.viewRadius(distance)
	for _, peer := range peers {
		if peer.distance2 > span*span {
			continue
		}
		e, ok := s.entities.GetPtr(peer.body)
		if !ok || e.javaPlayer != peer.q {
			continue
		}
		px, py, pz := peer.pos[0], peer.pos[1], peer.pos[2]
		if !sess.canRefreshPair(e.ID, px, pz) {
			continue
		}
		sx, sz := chunkCenterAt(px, pz)
		if !s.canObserveBody(sess, e, cx, cz, sx, sz, peer.distance2, radius) {
			if peer.seenByMover {
				s.unpairEnt(sess, e.ID)
			}
			continue
		}
		if !peer.seenByMover {
			s.pairLivePlayer(sess, e, px, py, pz)
		}
	}
	for _, e := range objects {
		if sess.canRefreshPair(e.ID, e.X, e.Z) {
			s.evalPair(sess, e)
		}
	}
	return true
}

// Distances in both directions use the same snapshot. The player
// range is 32 chunks, already the maximum negotiated view. Passengers
// can only increase it. Keep the type-specific limit for other bodies.
func (s *Server) canObserveBody(viewer *Session, e *Entity, vx, vz, cx, cz int, distance2 float64, radius int) bool {
	if !trackingEligible(viewer, e) {
		return false
	}
	span := float64(16 * radius)
	if e.Type != EntityTypePlayer {
		span = min(span, s.trackRangeBlocks(e))
	}
	return distance2 <= span*span && viewer.columnSeenFrom(vx, vz, radius, cx, cz)
}

func (sess *Session) canRefreshPair(id int32, x, z float64) bool {
	old := sess.beforeTeleportColumns
	if old == nil {
		return true
	}
	cx, cz := chunkCenterAt(x, z)
	return old[[2]int{cx, cz}] || sess.tracksEntity(id)
}

// Java player pairing reads metadata, equipment and attributes without
// changing the body. Pass only the live pose to the spawn encoder. An
// unusual binding that could run a different pairing path still uses a
// detached copy, so it cannot resolve an owner or change a boss bar on
// the registered body.
func (s *Server) pairLivePlayer(viewer *Session, body *Entity, x, y, z float64) {
	if body.Type == EntityTypePlayer && body.javaPlayer != nil && !body.HasProjOwner && body.Item.ID == 0 && body.witherBar == nil {
		viewer.setTracked(body.ID, true)
		_ = s.sendPairingAt(viewer, body, x, y, z, false)
		return
	}
	live := *body
	live.X, live.Y, live.Z = x, y, z
	s.pairEnt(viewer, &live)
}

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
		s.pairLivePlayer(viewer, body, x, y, z)
	}
}
