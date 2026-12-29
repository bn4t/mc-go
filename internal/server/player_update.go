package server

import "slices"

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
		var pkts [2]sendPkt
		n := 0
		if u.relative != nil {
			pkts[n] = sendPkt{id: u.id(ids), data: u.relative}
			n++
		}
		if u.head != nil {
			pkts[n] = sendPkt{id: ids.PlayRotateHead, data: u.head}
			n++
		}
		_ = q.writeBatch(pkts[:n])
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

type pendingTrackedPlayerUpdate struct {
	body int32
	dim  string
	u    trackedPlayerUpdate
}

// trackedPlayerBatch collects ordinary player movement/head updates during
// Pass 1 of playerTickForFrameOwned so they fan out in one receiver-partitioned
// parallel pass. Workers own disjoint receivers (no lock contention on trackMu
// or outMu) and enqueue all matching peer packets for a receiver in deterministic
// source order under a single outMu acquisition.
type trackedPlayerBatch struct {
	active  bool
	entries []pendingTrackedPlayerUpdate
	byBody  []int32         // dense lookup: byBody[body-minID] = entryIdx + 1
	byMap   map[int32]int32 // sparse fallback when entity ID span is large
}

func (s *Server) queueTrackedPlayerUpdate(body int32, dim string, u trackedPlayerUpdate) {
	b := &s.simulation.playerTrack
	b.entries = append(b.entries, pendingTrackedPlayerUpdate{body: body, dim: dim, u: u})
}

func (s *Server) flushTrackedPlayerBatch() {
	b := &s.simulation.playerTrack
	if len(b.entries) == 0 {
		return
	}
	entries := b.entries
	if len(entries) == 1 {
		e := entries[0]
		entries[0] = pendingTrackedPlayerUpdate{}
		b.entries = entries[:0]
		s.sendTrackedPlayerUpdate(e.body, e.dim, e.u)
		return
	}
	s.sendTrackedPlayerBatch(entries)
	clear(entries)
	b.entries = entries[:0]
}

func (s *Server) sendTrackedPlayerBatch(entries []pendingTrackedPlayerUpdate) {
	b := &s.simulation.playerTrack
	receivers := s.sessions.connectionsInOrder()
	if len(receivers) == 0 {
		return
	}
	for len(entries) > 0 {
		if len(entries) == 1 {
			e := entries[0]
			s.sendTrackedPlayerUpdate(e.body, e.dim, e.u)
			return
		}
		minID, maxID := int64(entries[0].body), int64(entries[0].body)
		singleDim := entries[0].dim
		for i := 1; i < len(entries); i++ {
			id := int64(entries[i].body)
			if id < minID {
				minID = id
			} else if id > maxID {
				maxID = id
			}
			if singleDim != "" && entries[i].dim != singleDim {
				singleDim = ""
			}
		}
		span := maxID - minID + 1
		denseLimit := min(max(int64(4096), int64(len(entries))*8), int64(1<<20))
		var dense []int32
		var sparse map[int32]int32
		limit := len(entries)
		if span > 0 && span <= denseLimit {
			if cap(b.byBody) < int(span) {
				b.byBody = make([]int32, int(span))
			} else {
				b.byBody = b.byBody[:int(span)]
			}
			dense = b.byBody
			for i := range entries {
				off := int(int64(entries[i].body) - minID)
				if dense[off] != 0 {
					limit = i
					break
				}
				dense[off] = int32(i + 1)
			}
		} else {
			if b.byMap == nil {
				b.byMap = make(map[int32]int32, len(entries))
			}
			sparse = b.byMap
			for i := range entries {
				if _, dup := sparse[entries[i].body]; dup {
					limit = i
					break
				}
				sparse[entries[i].body] = int32(i)
			}
		}
		chunk := entries[:limit]
		s.simulationRanges(len(receivers), 16, func(first, last int) {
			var matchedBuf [64]int32
			matched := matchedBuf[:0]
			var pktBuf [128]sendPkt
			pkts := pktBuf[:0]
			for _, q := range receivers[first:last] {
				if q.state.Load() != StatePlay || !q.spawned.Load() {
					continue
				}
				qDim := q.dimName()
				if singleDim != "" && qDim != singleDim {
					continue
				}
				matched = matched[:0]
				alreadySorted := false
				q.trackMu.Lock()
				if nTracked := len(q.trackedEnts); nTracked > 0 {
					if len(chunk) < nTracked {
						alreadySorted = true
						for idx := range chunk {
							e := &chunk[idx]
							if singleDim != "" || e.dim == qDim {
								if _, ok := q.trackedEnts[e.body]; ok {
									matched = append(matched, int32(idx))
								}
							}
						}
					} else if dense != nil {
						for id := range q.trackedEnts {
							off := int64(id) - minID
							if off >= 0 && off < span {
								if slot := dense[off]; slot != 0 {
									idx := slot - 1
									if singleDim != "" || chunk[idx].dim == qDim {
										matched = append(matched, idx)
									}
								}
							}
						}
					} else {
						for id := range q.trackedEnts {
							if idx, ok := sparse[id]; ok {
								if singleDim != "" || chunk[idx].dim == qDim {
									matched = append(matched, idx)
								}
							}
						}
					}
				}
				q.trackMu.Unlock()
				if len(matched) == 0 {
					continue
				}
				if !alreadySorted && len(matched) > 1 {
					slices.Sort(matched)
				}
				ids := &q.ver.IDs
				for _, idx := range matched {
					u := &chunk[idx].u
					if u.relative != nil {
						pkts = append(pkts, sendPkt{id: u.id(ids), data: u.relative})
					}
					if u.head != nil {
						pkts = append(pkts, sendPkt{id: ids.PlayRotateHead, data: u.head})
					}
				}
				_ = q.writeBatch(pkts)
				clear(pkts)
				pkts = pkts[:0]
			}
		})
		if dense != nil {
			for i := range chunk {
				dense[int(int64(chunk[i].body)-minID)] = 0
			}
			if cap(b.byBody) > 65536 && int(span) < cap(b.byBody)/4 {
				b.byBody = nil
			}
		} else {
			clear(sparse)
		}
		entries = entries[limit:]
	}
}
