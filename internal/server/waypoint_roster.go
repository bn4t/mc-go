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
	return wpMotionFits(n, limit) && (m.candidates == nil || wpBitsFit(n, limit)) && s.wpSameInputs(m)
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
	var changed atomic.Bool
	s.simulationRanges(n, 64, func(first, last int) {
		for i := first; i < last; i++ {
			a := &m.peers[i]
			q, e := a.view.session, m.checking[i]
			if !q.active.Load() || e.javaPlayer != q || e.Dim != a.view.dimension || len(e.Passengers) != 0 ||
				s.wpViewForBody(q, q.entityID.Load(), e) != a.view || s.wpSourceOf(e, nil) != a.source {
				changed.Store(true)
				return
			}
		}
	})
	return !changed.Load()
}

// Each registered participant must account for exactly one bound
// body. An extra bound player or even a temporarily suppressed
// non-player transmitter requires the general path.
func (s *Server) wpCollectBodies(m *wpMotionIndex) bool {
	entities := s.entities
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
	checked := 0
	s.sessions.Range(func(_, u any) bool {
		q := u.(*Session)
		id := q.entityID.Load()
		if q.state.Load() != StatePlay || id == 0 {
			return true
		}
		i, ok := m.slot[q]
		if !ok || m.checking[i] != nil || id != m.peers[i].source.id {
			checked = -1
			return false
		}
		e := entities.byID[id]
		if e == nil {
			checked = -1
			return false
		}
		m.checking[i] = e
		checked++
		return true
	})
	return checked == len(m.peers)
}
