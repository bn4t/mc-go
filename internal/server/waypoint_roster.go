package server

import (
	"runtime/debug"
	"sync/atomic"
)

// A fully settled table already contains the results of the last
// movement. Recheck every source and receiver before skipping the
// periodic capture. Pending view centers or a lower memory budget
// still need the ordinary frame.
func (s *Server) wpMotionCurrent() bool {
	m := s.wpMotion
	if m == nil || m.centers != 0 {
		return false
	}
	limit := debug.SetMemoryLimit(-1)
	n := len(m.peers)
	return wpMotionFits(n, limit) && (m.candidates == nil || wpBitsFit(n, limit)) && (!m.hasOut || wpLinksFit(n, limit)) && s.wpSameInputs(m)
}

// Capture the association between a session and its live body once.
// Do not hold the manager lock while taking session locks. The owner
// keeps the world still until all input checks finish.
func (s *Server) wpSameInputs(m *wpMotionIndex) bool {
	n := len(m.peers)
	if len(m.checking) != n {
		m.checking = make([]*Entity, n)
	}
	defer clear(m.checking)
	if !s.wpCollectBodies(m) {
		return false
	}
	serverVD := s.currentViewDistance()
	var changed atomic.Bool
	s.simulationRanges(n, 64, func(first, last int) {
		for i := first; i < last; i++ {
			a := &m.peers[i]
			q, e := a.view.session, m.checking[i]
			if !s.wpMatchesPeerWithVD(a, q, e, serverVD) {
				changed.Store(true)
				return
			}
		}
	})
	return !changed.Load()
}

// wpVerifyTouched makes every light check confirm its result with the full one.
// Tests turn it on.
var wpVerifyTouched bool

// wpCheckTouched replaces the full check after one player's packet. A changed
// position, mode, dimension or body marks its player dirty until the end of the
// step. Range attributes and new sources ask for the full check themselves.
func (s *Server) wpCheckTouched(sess *Session) {
	m := s.wpMotion
	if m == nil || m.recheck {
		return
	}
	if !s.gameRuleBool("minecraft:locator_bar") {
		s.wpMotion = nil
		return
	}
	s.entities.mu.RLock()
	known := len(s.entities.byID) == len(s.entities.unbound)+len(m.peers)
	s.entities.mu.RUnlock()
	if !known || s.entities.waypointSpawn.Load() || m.members == nil || s.sessions.snapshot() != m.members {
		m.recheck = true
		return
	}
	distance := s.currentViewDistance()
	same := func(p *playerRecord) bool {
		i, ok := m.slot[p.java]
		if p.java == nil || !ok {
			return false
		}
		e, ok := s.entities.GetPtr(p.entityID.Load())
		return ok && s.wpMatchesPeerWithVD(&m.peers[i], p.java, e, distance)
	}
	ok := same(&sess.playerRecord)
	s.playerDirtyMu.Lock()
	if one := s.playerDirtyOne; ok && one != nil && one != &sess.playerRecord {
		ok = same(one)
	}
	for p := range s.playerDirty {
		ok = ok && same(p)
	}
	s.playerDirtyMu.Unlock()
	if !ok {
		m.recheck = true
	} else if wpVerifyTouched && !s.wpSameInputs(m) {
		for _, q := range m.sessions {
			if q.state.Load() != StatePlay || !q.active.Load() {
				return // a connection can close at any time
			}
		}
		panic("locator input changed without a mark")
	}
}

// wpRegular admitted a live, non-passenger player with matching
// source and receiver positions, UUIDs and modes. Rebuild the view
// once. The source's block and chunk derive from the same position,
// and an active current-version player never has a first-tick delay.
func (s *Server) wpMatchesPeer(a *wpMotionPeer, q *Session, e *Entity) bool {
	return s.wpMatchesPeerWithVD(a, q, e, s.currentViewDistance())
}

func (s *Server) wpMatchesPeerWithVD(a *wpMotionPeer, q *Session, e *Entity, serverVD int) bool {
	id := q.entityID.Load()
	if q.state.Load() != StatePlay || !q.active.Load() || id != a.source.id || e.ID != id ||
		e.javaPlayer != q || e.Dim != a.view.dimension || len(e.Passengers) != 0 {
		return false
	}
	if e.Type != EntityTypePlayer || q.ver.Protocol != ProtocolVersion {
		return s.wpViewForBody(q, id, e) == a.view && s.wpSourceOf(e, nil) == a.source
	}
	if q.wpSourceWithdrawn || e.UUID != a.source.uuid {
		return false
	}
	if len(e.AttrBase) == 0 && len(e.AttrMods) == 0 && wpDefaultRanges {
		return s.wpViewMatchesRegular(q, &a.view, serverVD)
	}
	return s.wpViewForBody(q, id, e) == a.view && s.mobAttr(e, "player", "waypoint_transmit_range", 0) == a.source.transmit
}

var wpDefaultRanges = func() bool {
	base := entityAttrBases["player"]
	receive, ok := base["waypoint_receive_range"]
	return (!ok || receive == 6e7) && base["waypoint_transmit_range"] == 6e7
}()

// Each registered participant must account for exactly one bound
// body. An extra bound player or even a temporarily suppressed
// non-player transmitter requires the general path.
func (s *Server) wpCollectBodies(m *wpMotionIndex) bool {
	entities := s.entities
	entities.waypointSpawn.Store(false)
	entities.mu.RLock()
	defer entities.mu.RUnlock()
	if len(entities.byID) != len(entities.unbound)+len(m.peers) {
		return false
	}
	for _, e := range entities.unbound {
		if wpCanTransmit(e) {
			return false
		}
	}
	roster := s.sessions.snapshot()
	if roster == nil {
		return false
	}
	if roster == m.members {
		// This generation consists solely of indexed peers. Re-read
		// each current entity, even with no change of connection.
		if len(m.ids) == len(m.peers) {
			for i, id := range m.ids {
				e := entities.byID[id]
				if e == nil {
					return false
				}
				m.checking[i] = e
			}
			return true
		}
		for i := range m.peers {
			e := entities.byID[m.peers[i].source.id]
			if e == nil {
				return false
			}
			m.checking[i] = e
		}
		return true
	}
	m.members = nil
	checked := 0
	for _, entry := range roster.entries {
		q := entry.player
		id := q.entityID.Load()
		if q.state.Load() != StatePlay || id == 0 {
			continue
		}
		i, ok := m.slot[q]
		if !ok || m.checking[i] != nil || id != m.peers[i].source.id {
			return false
		}
		e := entities.byID[id]
		if e == nil {
			return false
		}
		m.checking[i] = e
		checked++
	}
	if checked != len(m.peers) {
		return false
	}
	// A connection outside Play can enter without a directory change.
	// Never reuse the mapping while any such participant is present.
	if len(roster.entries) == checked {
		m.members = roster
	}
	return true
}
