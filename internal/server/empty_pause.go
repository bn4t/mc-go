package server

import "log"

// DefaultPauseWhenEmptySeconds is the dedicated server's default timeout.
const DefaultPauseWhenEmptySeconds = 60

func (s *Server) emptyPauseThreshold() int32 {
	return s.PauseWhenEmptySeconds * int32(DefaultTickRate)
}

// PausedWhenEmpty reports whether the dedicated empty-server timeout elapsed.
func (s *Server) PausedWhenEmpty() bool {
	limit := s.emptyPauseThreshold()
	return limit > 0 && s.emptyTicks.Load() >= limit
}

func (s *Server) hasAdmittedPlayersOwned() bool {
	return len(s.statusPlayers) != 0 || s.OnlineCount() != 0 && len(s.activePlayersOwned()) != 0
}

// emptyPauseTickOwned counts paced server ticks, including frozen frames.
// Initial Login and Configuration reservations do not count as admissions.
func (s *Server) emptyPauseTickOwned() bool {
	limit := s.emptyPauseThreshold()
	if limit <= 0 || s.ShuttingDown() {
		return false
	}
	if s.clock.isSprinting() || s.hasAdmittedPlayersOwned() {
		s.emptyTicks.Store(0)
		return false
	}
	if s.emptyTicks.Load() >= limit {
		return true
	}
	if s.emptyTicks.Add(1) < limit {
		return false
	}
	s.retiringForcedTerrain = nil
	s.capturePausedForcedEntitiesOwned()
	log.Printf("Server empty for %d seconds, pausing", s.PauseWhenEmptySeconds)
	savingEnabled := !s.autosaveOff.Load()
	var err error
	switch {
	case s.WorldDir != "":
		err = s.saveWorldDir(savingEnabled)
	case s.WorldPath != "" && savingEnabled:
		err = s.saveWorldOwned()
	}
	if err != nil {
		log.Printf("save world before empty pause: %v", err)
	}
	if s.dataPath() != "" {
		if err := s.saveServerDataOwned(); err != nil {
			log.Printf("save server data before empty pause: %v", err)
		}
	}
	return true
}
