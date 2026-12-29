package server

import (
	"encoding/binary"
	"math"

	"mc-go/internal/protocol"
)

// Scratch belongs to one locator index. The owner publishes a read-only
// set of possible positions, then each worker writes separate rows.
// A row says only which pairs might need inspection. It cannot accept a
// movement, create a packet or change the two players' connection history.
type wpMovementGroup struct {
	first   []uint8 // first request for each peer, one based
	rows    [packetGroupSize]wpMovementRow
	current *wpMovementRow
}

type wpMovementRow struct {
	slot     int
	from, to [3]float64
	block    bool
	peers    []int
}

// Decode only complete world positions for a speculative query. The
// handler still owns validation, plugins, collision and the final pose.
func wpRequestedPosition(p protocol.Packet) ([3]float64, bool) {
	var pos [3]float64
	if !(p.ID == IDPlayMovePosSB && len(p.Data) == 25 || p.ID == IDPlayMovePosRotSB && len(p.Data) == 33) {
		return pos, false
	}
	for i := range pos {
		pos[i] = math.Float64frombits(binary.BigEndian.Uint64(p.Data[i*8:]))
		if !(math.Abs(pos[i]) < 1.5e7) {
			return pos, false
		}
	}
	return pos, true
}

func (s *Server) planMovementMarkers(group []queuedPacket) *wpMotionIndex {
	m := s.wpMotion
	if m == nil || len(group) < 8 || len(group)*len(m.peers) < 4096 || m.centers != 0 {
		return nil
	}
	s.wpValidateMotion()
	if s.wpMotion != m {
		return nil
	}
	if m.group == nil {
		m.group = &wpMovementGroup{first: make([]uint8, len(m.peers))}
	}
	g := m.group
	clear(g.first)
	count := 0
	for seq := range group {
		r := &group[seq]
		row := &g.rows[seq]
		row.slot = -1
		i, ok := m.slot[r.session]
		if !ok || g.first[i] != 0 {
			continue
		}
		g.first[i] = uint8(seq + 1)
		pos, ok := wpRequestedPosition(r.packet)
		if !ok {
			continue
		}
		a := &m.peers[i]
		var next wpSource
		next.setPos(pos)
		if next.chunk != a.source.chunk || pos == a.source.pos {
			continue
		}
		row.block = next.blockPos != a.source.blockPos
		// This reader still appears in g.first. A later planned move
		// must observe it even if the owner will use a sparse row here.
		if a.sparseMovement(row.block) || len(a.byMove.words) != 0 && !a.anchor.contains(pos) {
			continue
		}
		row.slot, row.from, row.to = i, a.source.pos, pos
		count++
	}
	if count < 4 || count*len(m.peers) < 2048 {
		return nil
	}
	s.simulationRanges(len(group), 4, func(first, last int) {
		for seq := first; seq < last; seq++ {
			row := &g.rows[seq]
			if row.slot < 0 {
				continue
			}
			a := &m.peers[row.slot]
			row.peers = row.peers[:0]
			for j := range a.limits {
				if j == row.slot {
					continue
				}
				// Every earlier reader can change this pair. Include it even if
				// the position in its packet is missing, invalid or rejected.
				if prior := g.first[j]; prior != 0 && int(prior) <= seq || !m.stablePair(&a.limits[j], j, row.to, row.block) {
					row.peers = append(row.peers, j)
				}
			}
		}
	})
	return m
}

// A hook, a game rule change or a new cohort can invalidate the whole
// plan. Never resume it even if later validation succeeds.
func (s *Server) selectMovementMarkers(m *wpMotionIndex, seq int) *wpMotionIndex {
	if m == nil || m != s.wpMotion || m.recheck || m.centers != 0 {
		return nil
	}
	m.group.current = &m.group.rows[seq]
	return m
}

func (m *wpMotionIndex) stablePair(l *wpLimit, j int, pos [3]float64, block bool) bool {
	switch l.kind {
	case wpOnChunk:
		return true
	case wpOnBlock:
		return !block
	case wpInCone:
		var p *[3]float64
		if len(m.pos) == len(m.peers) {
			p = &m.pos[j]
		} else {
			p = &m.peers[j].source.pos
		}
		return l.contains(p[0]-pos[0], p[1]-pos[1], p[2]-pos[2])
	}
	return false
}
