package server

import (
	"math"

	"mc-go/internal/protocol"
)

// A live override may be zero. Keep the full signed value for Play.
// Bound wider Go settings at the wire limits before narrowing them.
func wireDistance(setting int) int32 {
	return int32(min(max(setting, math.MinInt32), math.MaxInt32))
}

func (s *Server) advertisedViewDistance() int32 {
	if v := s.liveViewDistance.Load(); v != nil {
		return *v
	}
	return wireDistance(s.ViewDistance)
}

func (s *Server) advertisedSimulationDistance() int32 {
	if v := s.liveSimulationDistance.Load(); v != nil {
		return *v
	}
	return wireDistance(s.SimulationDistance)
}

func (s *Server) currentViewDistance() int {
	return min(max(int(s.advertisedViewDistance()), minViewDistance), 32)
}

func (s *Server) currentSimulationDistance() int {
	return min(max(int(s.advertisedSimulationDistance()), 2), 32)
}

// SetViewDistance updates the live chunk radius and refreshes clients that
// have entered Play. Startup settings remain available through ViewDistance.
func (s *Server) SetViewDistance(distance int) {
	raw := wireDistance(distance)
	s.simulationAction(func() {
		before := s.currentViewDistance()
		s.liveViewDistance.Store(&raw)
		after := s.currentViewDistance()
		var body protocol.Buffer
		body.VarInt(raw)
		s.sessions.Range(func(_, value any) bool {
			sess := value.(*Session)
			if sess.state.Load() != StatePlay {
				return true
			}
			if sess.ver.Protocol == ProtocolVersion {
				_ = sess.write(sess.ids().PlayChunkCacheRadius, body.Bytes())
			}
			if sess.spawned.Load() && sess.viewRadius(before) != sess.viewRadius(after) {
				x, _, z, _, _, _ := sess.Pos()
				cx, cz := chunkCenterAt(x, z)
				_ = s.sendWindow(sess, cx, cz)
			}
			return true
		})
	})
}

// SetSimulationDistance updates the live simulation radius and the value
// advertised to current and future players.
func (s *Server) SetSimulationDistance(distance int) {
	raw := wireDistance(distance)
	s.simulationAction(func() {
		s.liveSimulationDistance.Store(&raw)
		var body protocol.Buffer
		body.VarInt(raw)
		s.sessions.Range(func(_, value any) bool {
			sess := value.(*Session)
			if sess.state.Load() == StatePlay && sess.ver.Protocol == ProtocolVersion {
				_ = sess.write(sess.ids().PlaySetSimulationDistance, body.Bytes())
			}
			return true
		})
	})
}
