package server

import (
	"math"
	"runtime/debug"
	"sync/atomic"
)

// Only ordinary Java movement can use this index. The simulation
// owner maintains both directions of every link. Changes that can
// remake a connection use the general packet path.
type wpMotionIndex struct {
	group      *wpMovementGroup
	peers      []wpMotionPeer
	slot       map[*Session]int
	pending    []wpPending
	candidates []int
	recheck    bool
	centers    int
}

type wpMotionPeer struct {
	view          wpView
	source        wpSource
	limits        []wpLimit
	byMove        wpMovementBits
	anchor        wpAnchor
	centerChanged bool
}

type wpPending struct {
	other    int
	outgoing wpLimit
}

// Angular limits are measured relative to the horizontal line joining
// the two players. Both directions rotate by the same angle, even when
// both players are moving. A pair also has two independent packet
// histories. Only a turn inside *both* limits can skip both visits.
type wpLimit struct {
	x, z         float64
	lower, upper float32
	kind         uint8
}

const (
	wpUnstable uint8 = iota
	wpOnBlock
	wpOnChunk
	wpInCone
	wpAlways
)

func wpMotionLimit(from, to *wpMotionPeer, c *wpConn) wpLimit {
	if c == nil || c.uuid != from.source.uuid {
		return wpLimit{}
	}
	switch c.kind {
	case wpKindVec3i:
		if c.lastPos == from.source.blockPos {
			return wpLimit{kind: wpOnBlock}
		}
	case wpKindChunk:
		if c.lastChunk == from.source.chunk && !to.view.visible(c.lastChunk) {
			return wpLimit{kind: wpOnChunk}
		}
	case wpKindAzimuth:
		if !to.view.visible(from.source.chunk) {
			return wpAngleLimit(to.view.x-from.view.x, to.view.y-from.view.y, to.view.z-from.view.z, c.lastAngle)
		}
	}
	// A marker already broken at rest (such as a visible but very high
	// azimuth source) must take the full path even on a stationary tick.
	return wpLimit{}
}

// mthAtan2 normalizes with a single reciprocal-root refinement.
// TestWaypointAngleBound brackets its normalized length in [0.997,1.001].
// The 1/256 sine grid therefore misses the acute angle by at most
// (0.003 + 1/512)/0.69 < 0.0072 radians. After the residual correction
// the error is below 0.003 * 0.0072 + 1e-7. Reserve 0.00005 radians
// including float rounding of the packet and both interval endpoints.
const wpAngleReserve = 0.00005

func wpAngleLimit(x, y, z float64, last float32) wpLimit {
	if math.Sqrt(x*x+y*y+z*z) <= wpAzimuthDist {
		return wpLimit{}
	}
	if x*x+z*z < 1 || x == 0 {
		return wpLimit{kind: wpAlways}
	}
	const margin = wpAzimuthEpsilon - wpAngleReserve
	shift := float64(last) - math.Atan2(x, -z)
	if math.Abs(shift) >= margin {
		return wpLimit{kind: wpAlways}
	}
	return wpLimit{x: x, z: z, lower: float32(shift - margin), upper: float32(shift + margin), kind: wpInCone}
}

// A positive dot product puts the turn within a quarter revolution.
// The cross product divided by the dot product is tan(turn). Between
// zero and pi/2 the tangent's magnitude exceeds the turn's, so these
// strict comparisons are conservative. Crossing the X axis sign cut,
// entering the 332-block sphere or moving close to vertical always
// goes through the exact packet decision.
func (l *wpLimit) contains(x, y, z float64) bool {
	if l.x*x <= 0 {
		return false
	}
	h := x*x + z*z
	if h < 1 || (h <= wpAzimuthDist*wpAzimuthDist+1 && math.Sqrt(x*x+y*y+z*z) <= wpAzimuthDist) {
		return false
	}
	dot := l.x*x + l.z*z
	cross := l.x*z - l.z*x
	return dot > 0 && cross > float64(l.lower)*dot && cross < float64(l.upper)*dot
}

func wpLinkLimits(a, b *wpMotionPeer, i, j int, ab, ba wpLimit) bool {
	if ab.kind == wpUnstable || ba.kind == wpUnstable {
		return false
	}
	if ab.kind == wpInCone && ba.kind == wpInCone {
		ab.lower = max(ab.lower, ba.lower)
		ab.upper = min(ab.upper, ba.upper)
		ba.lower, ba.upper = ab.lower, ab.upper
	} else if ab.kind >= wpInCone || ba.kind >= wpInCone {
		// A vector can persist after a range change. Mixed pairs and
		// directions at the edge of the trigger get a full refresh.
		ab, ba = wpLimit{kind: wpAlways}, wpLimit{kind: wpAlways}
	}
	a.limits[j] = ab
	b.limits[i] = ba
	a.updateMotionKinds(i, j, b)
	return true
}

// All admitted endpoints are unsuppressed in the fast path. This
// coordinate envelope puts the longest possible pair strictly below
// both 60-million-block ranges. Custom attributes, rides, spectators,
// other transmitters or a dimension change use the full visitor.
func wpRegular(view *wpView, src *wpSource) bool {
	q := view.session
	return q.ver.Protocol == ProtocolVersion && q.active.Load() && q.state.Load() == StatePlay &&
		view.id != 0 && view.id == src.id && view.uuid == src.uuid && !view.spectator && !src.spectator &&
		view.receive == 6e7 && src.transmit == 6e7 && src.alive && !src.passenger && !src.firstTick &&
		math.Abs(view.x) < 1.5e7 && math.Abs(view.y) < 1.5e7 && math.Abs(view.z) < 1.5e7 &&
		src.pos == [3]float64{view.x, view.y, view.z}
}

// A regular tick still captures all inputs. Reuse the incremental
// result only if every input agrees, then visit any changed centers.
func (s *Server) wpReuseFrame(views []wpView, frame *wpFrame) bool {
	n := len(views)
	if n < 32 || n != len(frame.senders) || !wpMotionFits(n, debug.SetMemoryLimit(-1)) {
		s.wpMotion = nil
		return false
	}
	current := s.wpMotion
	if current != nil && len(current.peers) != n {
		current = nil
	}
	for i := range views {
		v := &views[i]
		f := frame.byID[v.id]
		if f == nil || f.dimension != views[0].dimension || v.dimension != f.dimension || f.passengers != nil || !wpRegular(v, &f.source) {
			s.wpMotion = nil
			return false
		}
		if current != nil {
			j, ok := current.slot[v.session]
			if !ok || current.peers[j].view != *v || current.peers[j].source != f.source {
				current = nil
			}
		}
	}
	s.wpMotion = current
	if current != nil && current.candidates != nil && !wpBitsFit(n, debug.SetMemoryLimit(-1)) {
		current.candidates = nil
		for i := range current.peers {
			current.peers[i].byMove = wpMovementBits{}
		}
	}
	if current != nil && current.centers != 0 {
		s.wpSettleCenters(current, frame)
	}
	return current != nil
}

// The optional matrix needs one 32-byte limit for each ordered pair.
// Reserve at most one eighth of Go's soft memory limit for its backing
// arrays. Divide before multiplying so large rosters cannot wrap.
// A negative argument to SetMemoryLimit reads the current limit.
func wpMotionFits(n int, limit int64) bool {
	return n >= 32 && limit/8/32/int64(n) >= int64(n)
}

// Run only after a full frame, including the initial marker packets.
func (s *Server) wpBuildMotion(views []wpView, frame *wpFrame) {
	n := len(views)
	if n < 32 || len(frame.senders) != n || !wpMotionFits(n, debug.SetMemoryLimit(-1)) {
		return
	}
	m := &wpMotionIndex{slot: make(map[*Session]int, n), peers: make([]wpMotionPeer, n), recheck: true}
	for i := range views {
		v := &views[i]
		f := frame.byID[v.id]
		if f == nil || f.dimension != views[0].dimension || v.dimension != f.dimension || f.passengers != nil || !wpRegular(v, &f.source) {
			return
		}
		body, ok := s.entities.GetPtr(v.id)
		if !ok || body.javaPlayer != v.session {
			return
		}
		m.slot[v.session] = i
		m.peers[i] = wpMotionPeer{view: *v, source: f.source, anchor: wpAnchorAt(f.source.pos)}
	}
	var failed atomic.Bool
	// First read disjoint receiver tables. Only after all tables are
	// sampled can we combine each pair's two independent movement limits.
	s.simulationRanges(n, 16, func(first, last int) {
		for i := first; i < last; i++ {
			a := &m.peers[i]
			a.limits = make([]wpLimit, n)
			q := a.view.session
			q.wpMu.Lock()
			if len(q.wpConns) != n-1 {
				failed.Store(true)
			}
			for j := range m.peers {
				if i == j {
					continue
				}
				b := &m.peers[j]
				a.limits[j] = wpMotionLimit(b, a, q.wpConns[b.source.id])
			}
			q.wpMu.Unlock()
		}
	})
	if failed.Load() {
		return
	}
	s.simulationRanges(n, 16, func(first, last int) {
		for i := first; i < last; i++ {
			a := &m.peers[i]
			for j := i + 1; j < n; j++ {
				b := &m.peers[j]
				if !wpLinkLimits(a, b, i, j, b.limits[i], a.limits[j]) {
					failed.Store(true)
				}
			}
		}
	})
	if !failed.Load() {
		if wpBitsFit(n, debug.SetMemoryLimit(-1)) {
			s.wpClassifyMotion(m)
		}
		s.wpMotion = m
	}
}

// The first movement following a command, world step, plugin callback
// or other action rechecks the published inputs. Changes to a table
// itself discard the index at the mutation site.
func (s *Server) wpValidateMotion() {
	m := s.wpMotion
	if m == nil || !m.recheck {
		return
	}
	m.recheck = false
	if !s.gameRuleBool("minecraft:locator_bar") {
		s.wpMotion = nil
		return
	}
	checked := 0
	s.sessions.Range(func(_, u any) bool {
		q := u.(*Session)
		if q.state.Load() != StatePlay || q.entityID.Load() == 0 {
			return true
		}
		i, ok := m.slot[q]
		if !ok || !q.active.Load() {
			checked = -1
			return false
		}
		a := &m.peers[i]
		if v := s.wpViewOf(q); v != a.view {
			checked = -1
			return false
		}
		e, ok := s.entities.GetPtr(a.source.id)
		if !ok || e.javaPlayer != q || e.Dim != a.view.dimension || len(e.Passengers) != 0 || s.wpSourceOf(e, nil) != a.source {
			checked = -1
			return false
		}
		checked++
		return true
	})
	if checked != len(m.peers) {
		s.wpMotion = nil
		return
	}
	// The ordinary path still applies to all worlds with non-player
	// transmitters, including temporarily suppressed transmitters.
	s.entities.mu.RLock()
	for _, e := range s.entities.unbound {
		if wpCanTransmit(e) {
			s.wpMotion = nil
			break
		}
	}
	s.entities.mu.RUnlock()
}

func (s *Server) wpVisitMovement(q *Session, body *Entity, moved bool) bool {
	m := s.wpMotion
	i, ok := m.slot[q]
	if !ok || body.javaPlayer != q || len(body.Passengers) != 0 {
		return false
	}
	a := &m.peers[i]
	view, src := s.wpViewOf(q), s.wpSourceOf(body, nil)
	if !wpRegular(&view, &src) || view.id != a.view.id || view.uuid != a.view.uuid || view.dimension != a.view.dimension || body.Dim != view.dimension {
		return false
	}
	if !moved {
		return !a.centerChanged && view == a.view && src == a.source
	}
	center := a.centerChanged || view.cx != a.view.cx || view.cz != a.view.cz || view.radius != a.view.radius || src.chunk != a.source.chunk
	before := a.source.blockPos
	block := src.blockPos != before
	share := block && !center && m.centers == 0 && wpAdjacentBlocks(before, src.blockPos)
	var update wpBlockUpdate
	rebase := len(a.byMove.words) > 0 && !a.anchor.contains(src.pos)
	if rebase {
		a.anchor = wpAnchorAt(src.pos)
	}
	// Consume a proposal only for the exact old and accepted poses.
	// In particular a correction, center change or clipped movement
	// must walk the general row. Recheck candidates at commit time.
	var candidates []int
	n := len(a.limits)
	if m.group != nil && m.group.current != nil {
		row := m.group.current
		m.group.current = nil
		if !rebase && !center && m.centers == 0 && !m.recheck && row.slot == i && row.from == a.source.pos && row.to == src.pos {
			candidates = row.peers
			n = len(candidates)
		}
	}
	if !rebase && n == len(a.limits) && !center && m.centers == 0 && a.sparseMovement(block) {
		m.candidates = a.byMove.appendTo(m.candidates[:0], block)
		candidates = m.candidates
		n = len(candidates)
	}
	a.view, a.source = view, src
	m.pending = m.pending[:0]
	for seq := range n {
		j := seq
		if candidates != nil {
			j = candidates[seq]
		}
		if i == j {
			continue
		}
		if !center && (m.centers == 0 || !m.peers[j].centerChanged) && m.stablePair(&a.limits[j], j, src.pos, block) {
			if rebase && a.limits[j].kind == wpInCone {
				a.updateMotionKinds(i, j, &m.peers[j])
			}
			continue
		}
		b := &m.peers[j]
		other := b.view.session
		other.wpMu.Lock()
		if share && a.limits[j].kind == wpOnBlock && update.send(s, other, other.wpConns[src.id], &src, before) {
			other.wpMu.Unlock()
			continue
		}
		s.wpRefresh(&b.view, src, other.wpConns[src.id], nil, false)
		limit := wpMotionLimit(a, b, other.wpConns[src.id])
		other.wpMu.Unlock()
		m.pending = append(m.pending, wpPending{j, limit})
	}
	// As in the full visitor, the source leg precedes the receiver leg.
	if len(m.pending) != 0 {
		q.wpMu.Lock()
		for _, p := range m.pending {
			b := &m.peers[p.other]
			id := b.source.id
			s.wpRefresh(&view, b.source, q.wpConns[id], nil, false)
			incoming := wpMotionLimit(b, a, q.wpConns[id])
			if !wpLinkLimits(a, b, i, p.other, p.outgoing, incoming) {
				// Complete this action, then let the next visitor handle any
				// connection that is already broken with static inputs.
				s.wpMotion = nil
			}
		}
		q.wpMu.Unlock()
	}
	if a.centerChanged {
		a.centerChanged = false
		m.centers--
	}
	return true
}

// The server publishes the new center *after* handling the mover's
// markers. A different source can move before the next tick. That
// source must see the new center immediately, but publishing the center
// itself does not produce any marker packets.
func (s *Server) wpPublishCenter(q *Session) {
	m := s.wpMotion
	if m == nil {
		return
	}
	i, ok := m.slot[q]
	if !ok {
		return
	}
	a := &m.peers[i]
	v := s.wpViewOf(q)
	before := a.view
	before.cx, before.cz, before.radius = v.cx, v.cz, v.radius
	if before != v {
		s.wpMotion = nil
		return
	}
	if v == a.view {
		return
	}
	a.view = v
	if !a.centerChanged {
		a.centerChanged = true
		m.centers++
	}
}

// Re-evaluate pending receiver rows at the ordinary world barrier,
// then re-anchor only their incident edges. No receiver lock overlaps
// another. An unstable result prevents reuse on the next movement.
func (s *Server) wpSettleCenters(m *wpMotionIndex, frame *wpFrame) {
	ids := make([]int, 0, m.centers)
	for i := range m.peers {
		if m.peers[i].centerChanged {
			ids = append(ids, i)
		}
	}
	s.simulationRanges(len(ids), 2, func(first, last int) {
		for _, i := range ids[first:last] {
			s.refreshWaypointFrame(frame, &m.peers[i].view)
		}
	})
	for _, i := range ids {
		a := &m.peers[i]
		q := a.view.session
		q.wpMu.Lock()
		for j := range m.peers {
			if i == j {
				continue
			}
			b := &m.peers[j]
			a.limits[j] = wpMotionLimit(b, a, q.wpConns[b.source.id])
		}
		q.wpMu.Unlock()
		for j := range m.peers {
			if i == j {
				continue
			}
			b := &m.peers[j]
			other := b.view.session
			other.wpMu.Lock()
			out := wpMotionLimit(a, b, other.wpConns[a.source.id])
			other.wpMu.Unlock()
			if !wpLinkLimits(a, b, i, j, out, a.limits[j]) {
				s.wpMotion = nil
				return
			}
		}
		a.centerChanged = false
	}
	m.centers = 0
}
