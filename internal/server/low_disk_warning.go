package server

// SendLowDiskSpaceWarning notifies connected 26.2 administrators that
// storage for the world is running low.
func (s *Server) SendLowDiskSpaceWarning() {
	s.simulationAction(s.sendLowDiskSpaceWarningOwned)
}

func (s *Server) sendLowDiskSpaceWarningOwned() {
	s.sessions.Range(func(_, value any) bool {
		sess := value.(*Session)
		if sess.state.Load() != StatePlay || sess.ver.Protocol != ProtocolVersion {
			return true
		}
		name := sess.getName()
		s.rulesMu.RLock()
		level := s.ops[name]
		s.rulesMu.RUnlock()
		if level >= 3 {
			_ = sess.write(sess.ids().PlayLowDiskSpaceWarning, nil)
		}
		return true
	})
}
