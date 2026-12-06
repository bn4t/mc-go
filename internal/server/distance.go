package server

import (
	"math"

	"mc-go/internal/protocol"
)

func (s *Server) currentViewDistance() int {
	if distance := s.liveViewDistance.Load(); distance != 0 {
		return int(distance)
	}
	return s.ViewDistance
}

func (s *Server) currentSimulationDistance() int {
	if distance := s.liveSimulationDistance.Load(); distance != 0 {
		return int(distance)
	}
	return s.SimulationDistance
}

// SetViewDistance updates the live chunk radius and refreshes clients that
// have entered Play. Startup settings remain available through ViewDistance.
func (s *Server) SetViewDistance(distance int) {
	distance = min(max(distance, 2), 32)
	s.simulationAction(func() {
		before := s.currentViewDistance()
		s.liveViewDistance.Store(int32(distance))
		var body protocol.Buffer
		body.VarInt(int32(distance))
		s.sessions.Range(func(_, value any) bool {
			sess := value.(*Session)
			if sess.state.Load() != StatePlay {
				return true
			}
			if sess.ver.Protocol == ProtocolVersion {
				_ = sess.write(sess.ids().PlayChunkCacheRadius, body.Bytes())
			}
			if sess.spawned.Load() && sess.viewRadius(before) != sess.viewRadius(distance) {
				x, _, z, _, _, _ := sess.Pos()
				_ = s.sendWindow(sess, int(math.Floor(x/16)), int(math.Floor(z/16)))
			}
			return true
		})
	})
}

// SetSimulationDistance updates the live simulation radius and the value
// advertised to current and future players.
func (s *Server) SetSimulationDistance(distance int) {
	distance = min(max(distance, 2), 32)
	s.simulationAction(func() {
		s.liveSimulationDistance.Store(int32(distance))
		var body protocol.Buffer
		body.VarInt(int32(distance))
		s.sessions.Range(func(_, value any) bool {
			sess := value.(*Session)
			if sess.state.Load() == StatePlay && sess.ver.Protocol == ProtocolVersion {
				_ = sess.write(sess.ids().PlaySetSimulationDistance, body.Bytes())
			}
			return true
		})
	})
}
