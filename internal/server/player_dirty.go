package server

import "mc-go/api/player"

// Setters only mark records. Publishing happens at an owned commit boundary,
// after temporary command dimension forks and multi-field transitions finish.
// The queue is bounded by records currently admitted to the runtime; repeated
// writes to one record coalesce without scanning all players on each action.
func (s *Server) markPlayerDirty(p *playerRecord) {
	if p == nil || !p.active.Load() {
		return
	}
	s.playerDirtyMu.Lock()
	defer s.playerDirtyMu.Unlock()
	if !p.active.Load() {
		return
	}
	// A single move typically marks the same record several times.
	// Promote to the ordinary set only for a multi-record action.
	if s.playerDirty == nil {
		if s.playerDirtyOne == nil || s.playerDirtyOne == p {
			s.playerDirtyOne = p
			return
		}
		s.playerDirty = map[*playerRecord]struct{}{s.playerDirtyOne: {}}
		s.playerDirtyOne = nil
	}
	s.playerDirty[p] = struct{}{}
}

func (s *Server) flushPlayerUpdatesOwned() {
	s.playerDirtyMu.Lock()
	one, dirty := s.playerDirtyOne, s.playerDirty
	s.playerDirtyOne, s.playerDirty = nil, nil
	s.playerDirtyMu.Unlock()
	if one != nil {
		s.flushPlayerRecordOwned(one)
	}
	for p := range dirty {
		s.flushPlayerRecordOwned(p)
	}
}

func (s *Server) flushPlayerRecordOwned(p *playerRecord) {
	if !p.active.Load() || p.left {
		return
	}
	s.playersMu.RLock()
	registered := s.players[p.ID()] == p
	s.playersMu.RUnlock()
	if !registered {
		return
	}
	state := p.snapshot()
	if previous := p.published.Load(); previous != nil && *previous == state {
		return
	}
	p.published.Store(&state)
	s.publishPlayerUpdateOwned(player.Update{Kind: player.Moved, Player: state}, nil)
}
