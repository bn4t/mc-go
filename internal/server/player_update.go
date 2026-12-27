package server

// These two packets are adjacent for an ordinary player. Their bodies
// are immutable across recipients. The protocol table still belongs to
// each recipient. Keep the standard queue and byte limits per packet.
type trackedPlayerUpdate struct {
	relative []byte
	id       func(idSet) int32
	head     []byte
}

func (u trackedPlayerUpdate) send(viewers []*Session, body int32, dim string) {
	for _, q := range viewers {
		if q.state.Load() != StatePlay || !q.spawned.Load() || q.dimName() != dim || !q.tracksEntity(body) {
			continue
		}
		ids := &q.ver.IDs
		if u.relative != nil {
			_ = q.write(u.id(ids), u.relative)
		}
		if u.head != nil {
			_ = q.write(ids.PlayRotateHead, u.head)
		}
	}
}

// Only the simulation owner advances a player's tracker. A worker gets
// distinct outbound queues and completes both packets for each viewer.
// Join all workers before allowing the next update, pairing or effect.
// Release the directory lock before a write can close a backed-up peer.
func (s *Server) sendTrackedPlayerUpdate(body int32, dim string, u trackedPlayerUpdate) {
	viewers := s.sessions.viewersOf(body, s.simulation.trackViewers[:0])
	if len(viewers) < 128 {
		u.send(viewers, body, dim)
	} else {
		s.simulationRanges(len(viewers), 64, func(first, last int) {
			u.send(viewers[first:last], body, dim)
		})
	}
	clear(viewers)
	s.simulation.trackViewers = viewers[:0]
}
