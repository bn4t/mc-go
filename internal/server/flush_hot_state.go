package server

import "sync"

type movedBodyEntry struct {
	e       *Entity
	x, y, z float64
	sec     [3]int
}

type movedViewerEntry struct {
	sess    *Session
	x, y, z float64
	sec     [3]int
}

// flushHotState holds active-set caches and reusable scratch buffers for
// gameTickOwned steps so idle players and non-participating entities avoid
// per-tick O(N) scans and heap allocations.
type flushHotState struct {
	// Protected by Server.dirtyMu.
	dirtyBlocksScratch map[blockSectionKey]*sectionChanges

	// Simulation-owner sleep tracking.
	sleepMembers   *sessionMembership
	sleepEntitySeq int32
	sleepActive    map[*Session]struct{}

	// Chunk-tick active set. chunkMu guards chunkTickActive so packet
	// handlers and window publication can mark sessions safely.
	chunkMu          sync.Mutex
	chunkTickMembers *sessionMembership
	chunkTickActive  map[*Session]struct{}

	// Vehicle/base-metadata tracking for Java player bodies.
	lastVehicleMembers   *sessionMembership
	lastVehicleEntitySeq int32
	baseMetaMu           sync.Mutex
	dirtyPlayerBase      map[int32]struct{}

	// Simulation-owner reusable buffers for entityTrackStep.
	trackBodies       []*Entity
	trackMovedBodies  []movedBodyEntry
	trackMovedViewers []movedViewerEntry
}

func (s *Server) markSleepActive(sess *Session) {
	if s == nil || sess == nil {
		return
	}
	if s.flushHot.sleepActive == nil {
		s.flushHot.sleepActive = make(map[*Session]struct{})
	}
	s.flushHot.sleepActive[sess] = struct{}{}
}

func (s *Server) markChunkTickActive(sess *Session) {
	if s == nil || sess == nil {
		return
	}
	s.flushHot.chunkMu.Lock()
	if s.flushHot.chunkTickActive == nil {
		s.flushHot.chunkTickActive = make(map[*Session]struct{})
	}
	s.flushHot.chunkTickActive[sess] = struct{}{}
	s.flushHot.chunkMu.Unlock()
}

func (s *Server) markPlayerBaseMetaDirty(id int32) {
	if s == nil || id == 0 {
		return
	}
	s.flushHot.baseMetaMu.Lock()
	if s.flushHot.dirtyPlayerBase == nil {
		s.flushHot.dirtyPlayerBase = make(map[int32]struct{})
	}
	s.flushHot.dirtyPlayerBase[id] = struct{}{}
	s.flushHot.baseMetaMu.Unlock()
}

// unboundTickMembers snapshots eligible non-Java-player entities from m.unbound.
// When no non-Java-player entities exist it returns nil in O(1) without scanning
// player bodies in m.byID.
func (m *Manager) unboundTickMembers(accept func(*Entity) bool) []tickMember {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.unbound) == 0 {
		return nil
	}
	var members []tickMember
	if accept == nil {
		members = make([]tickMember, 0, len(m.unbound))
	}
	for _, e := range m.unbound {
		if accept == nil || accept(e) {
			members = append(members, tickMember{e.ID, e.Type})
		}
	}
	return members
}
