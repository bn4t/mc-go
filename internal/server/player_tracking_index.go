package server

// Keep the generic live-position path for registrations without a
// Java owner. A neutral avatar uses its stored pose like a mob.
func (m *Manager) unboundTracking(dst []*Entity) ([]*Entity, bool) {
	if m.unboundCount.Load() == 0 {
		return dst, true
	}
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

// sessionBody resolves a session's registered player entity without locking
// Manager.mu in the common case. Removal clears *boundLive atomically, so a
// retired or replaced entity always falls back to Manager.GetPtr.
func (s *Server) sessionBody(q *Session, id int32) (*Entity, bool) {
	if id == 0 {
		return nil, false
	}
	if e := q.boundBody.Load(); e != nil {
		if e.ID == id && e.boundMgr == s.entities && e.boundLive != nil && e.boundLive.Load() {
			return e, true
		}
		if e.boundLive != nil && !e.boundLive.Load() {
			q.boundBody.CompareAndSwap(e, nil)
		}
	}
	e, ok := s.entities.GetPtr(id)
	if ok && e.javaPlayer == q && e.boundMgr == s.entities && e.boundLive != nil && e.boundLive.Load() {
		q.boundBody.Store(e)
	}
	return e, ok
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
	span2 := span * span
	var localPeers [128]trackingNeighbor
	var previous [64]int32
	peers, ids := s.sessions.trackingNeighbors(sess, x, z, span, body.ID, localPeers[:0], previous[:0])
	cx, cz := chunkCenterAt(x, z)
	livePose := x != body.X || y != body.Y || z != body.Z
	bodyID := body.ID
	bodyDim := body.Dim
	bodyEligible := !body.Dormant && (body.javaPlayer == nil || !body.javaPlayer.deathTrackingRetired)
	bodyIsPlayer := body.Type == EntityTypePlayer
	var bodyTrackRange float64
	if !bodyIsPlayer {
		bodyTrackRange = s.trackRangeBlocks(body)
	}
	bodyChunk := [2]int{cx, cz}
	for i := range peers {
		peer := &peers[i]
		viewer := peer.q
		visible := bodyEligible &&
			viewer.state.Load() == StatePlay &&
			!viewer.deathTrackingRetired &&
			!(viewer.dead && viewer.deathTicks >= playerDeathTrackingAge) &&
			viewer.entityID.Load() != bodyID &&
			viewer.dimName() == bodyDim
		if visible {
			vRadius := viewer.viewRadius(distance)
			vSpan := float64(16 * vRadius)
			if !bodyIsPlayer && bodyTrackRange < vSpan {
				vSpan = bodyTrackRange
			}
			if peer.distance2 > vSpan*vSpan {
				visible = false
			} else {
				vx, vz := chunkCenterAt(peer.pos[0], peer.pos[2])
				visible = chunkInTrackingView(vx, vz, vRadius, cx, cz) && viewer.deliveredFast(bodyChunk)
			}
		}
		if !visible {
			if peer.seesMover {
				s.unpairEnt(viewer, bodyID)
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
			if float64(dx*dx)+float64(dz*dz) > span2 {
				s.unpairEnt(sess, id)
			}
		}
	}
	radius := sess.viewRadius(distance)
	sessSpan := float64(16 * radius)
	sessSpan2 := sessSpan * sessSpan
	sessCanView := sess.state.Load() == StatePlay &&
		!sess.deathTrackingRetired &&
		!(sess.dead && sess.deathTicks >= playerDeathTrackingAge)
	sessDim := sess.dimName()
	sessID := sess.entityID.Load()
	sessBeforeTP := sess.beforeTeleportColumns
	sessSnap := sess.deliveredSnap.Load()
	if sessSnap != nil || !sessCanView || sessBeforeTP != nil {
		for i := range peers {
			peer := &peers[i]
			if peer.distance2 > span2 {
				continue
			}
			e, ok := s.sessionBody(peer.q, peer.body)
			if !ok || e.javaPlayer != peer.q {
				continue
			}
			px, py, pz := peer.pos[0], peer.pos[1], peer.pos[2]
			sx, sz := chunkCenterAt(px, pz)
			if sessBeforeTP != nil && !sessBeforeTP[[2]int{sx, sz}] && !sess.tracksEntity(e.ID) {
				continue
			}
			visible := sessCanView &&
				sessID != e.ID &&
				!e.Dormant &&
				e.Dim == sessDim &&
				!peer.q.deathTrackingRetired
			if visible {
				limit2 := sessSpan2
				if e.Type != EntityTypePlayer {
					lim := min(sessSpan, s.trackRangeBlocks(e))
					limit2 = lim * lim
				}
				if peer.distance2 > limit2 || !chunkInTrackingView(cx, cz, radius, sx, sz) {
					visible = false
				} else {
					col := [2]int{sx, sz}
					if sessSnap == nil || !deliveredInSnap(sessSnap, col) {
						sess.sentMu.Lock()
						visible = sess.deliveredLocked(col)
						sess.sentMu.Unlock()
					}
				}
			}
			if !visible {
				if peer.seenByMover {
					s.unpairEnt(sess, e.ID)
				}
				continue
			}
			if !peer.seenByMover {
				s.pairLivePlayer(sess, e, px, py, pz)
			}
		}
	} else {
		// Direct sent-map fallback without delivered hints: resolve bodies and
		// check geometry first, then verify delivered columns under one sentMu lock.
		type peerCheck struct {
			e           *Entity
			pos         [3]float64
			col         [2]int
			inRange     bool
			seenByMover bool
		}
		type pairAction struct {
			e    *Entity
			pos  [3]float64
			pair bool
		}
		var localChecks [128]peerCheck
		checks := localChecks[:0]
		for i := range peers {
			peer := &peers[i]
			if peer.distance2 > span2 {
				continue
			}
			e, ok := s.sessionBody(peer.q, peer.body)
			if !ok || e.javaPlayer != peer.q {
				continue
			}
			px, py, pz := peer.pos[0], peer.pos[1], peer.pos[2]
			sx, sz := chunkCenterAt(px, pz)
			inRange := sessID != e.ID &&
				!e.Dormant &&
				e.Dim == sessDim &&
				!peer.q.deathTrackingRetired
			if inRange {
				limit2 := sessSpan2
				if e.Type != EntityTypePlayer {
					lim := min(sessSpan, s.trackRangeBlocks(e))
					limit2 = lim * lim
				}
				inRange = peer.distance2 <= limit2 && chunkInTrackingView(cx, cz, radius, sx, sz)
			}
			if !inRange && !peer.seenByMover {
				continue
			}
			checks = append(checks, peerCheck{
				e:           e,
				pos:         [3]float64{px, py, pz},
				col:         [2]int{sx, sz},
				inRange:     inRange,
				seenByMover: peer.seenByMover,
			})
		}
		var localActions [16]pairAction
		actions := localActions[:0]
		if len(checks) > 0 {
			sess.sentMu.Lock()
			for i := range checks {
				c := &checks[i]
				visible := c.inRange && sess.deliveredLocked(c.col)
				if visible != c.seenByMover {
					actions = append(actions, pairAction{e: c.e, pos: c.pos, pair: visible})
				}
			}
			sess.sentMu.Unlock()
		}
		for i := range actions {
			a := &actions[i]
			if a.pair {
				s.pairLivePlayer(sess, a.e, a.pos[0], a.pos[1], a.pos[2])
			} else {
				s.unpairEnt(sess, a.e.ID)
			}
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
