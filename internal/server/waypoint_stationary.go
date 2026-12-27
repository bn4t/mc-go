package server

import "sync/atomic"

// An opening receiver visits existing sources and each existing
// receiver sees the joining source. Neither changes an old pair. Any
// direct visit of an old receiver or transmitter invalidates the proof,
// even if its position will be restored before the next frame.
func (s *Server) wpInvalidateFrame(id int32) {
	s.wpMotion = nil
	if id == 0 || s.wpStationary[id].session != nil {
		s.wpStationary = nil
	}
}

// When there are no movements asking for a pair index, remember only
// O(players) inputs. All old inputs must still be present and identical.
// A regular source is determined by its view (including the position,
// UUID and dimension). A changed view or removal needs a full pass.
func (s *Server) wpStationaryStep(views []wpView, frame *wpFrame) bool {
	previous := s.wpStationary
	s.wpStationary = nil
	n := len(views)
	if n < 32 || s.wpDemand || len(frame.senders) != n {
		return false
	}
	next := make(map[int32]wpView, n)
	var added []*wpFrameSource
	for i := range views {
		v := &views[i]
		f := frame.byID[v.id]
		if f == nil || f.dimension != views[0].dimension || v.dimension != f.dimension || f.passengers != nil || !wpRegular(v, &f.source) {
			return false
		}
		if _, duplicate := next[v.id]; duplicate {
			return false
		}
		next[v.id] = *v
		if previous != nil && previous[v.id] != *v {
			added = append(added, f)
		}
	}
	for _, f := range frame.senders {
		if next[f.source.id].session == nil {
			return false
		}
	}
	if n-len(added) != len(previous) {
		previous = nil
	}
	if previous != nil && len(added) == 0 {
		s.wpStationary = previous
		return true
	}

	var unstable atomic.Bool
	s.simulationRanges(n, 16, func(lo, hi int) {
		for i := lo; i < hi; i++ {
			v := &views[i]
			var sources []*wpFrameSource
			if previous[v.id].session != nil {
				sources = added
			}
			if !s.wpSettleReceiver(frame, v, sources) {
				unstable.Store(true)
			}
		}
	})
	if !unstable.Load() {
		s.wpStationary = next
	}
	return true
}
