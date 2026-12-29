package server

import (
	"cmp"
	"math/bits"
	"slices"
	"sync"
	"sync/atomic"
)

// movementRun postpones the visibility checks and locator visits of
// consecutive ordinary steps, which are nearly all the cost of a step, and
// then does them for all steps together.
//
// The result must equal handling each step alone. Everything a step sends
// belongs to one receiver and depends only on that receiver's pairings and
// markers, on fixed facts, and on positions. So one worker can replay the
// steps in order for its receivers, reading each position as it was at that
// step. Anything else that sends packets or changes those facts first
// completes the run, so no other packet changes its place.
type movementRun struct {
	open  bool           // a packet drain will complete the run
	marks *wpMotionIndex // nil while the locator bar is off
	steps []movementStep
	// A player in the middle of its own handler has already moved. Until its
	// step is complete the others must still see it at the old position.
	entering     *Session
	enteringFrom [3]float64

	objects   []*Entity // bodies without a Java owner
	objectMu  sync.Mutex
	receivers []*Session // sessions with an inbox
	order     []int32    // by locator slot: one-based step, zero for a bystander
	changed   []int      // slots with an unpublished center
	words     int
	visit     []uint64 // per step: pairs whose connections need the exact decision
	shift     []uint64 // per step: block markers that take the shared update
	meet      []uint64 // per step: receivers with a pairing to decide
	moved     []uint64 // slots of all steps
	broken    atomic.Bool
}

type movementStep struct {
	sess     *Session
	body     *Entity
	from, to [3]float64
	slot     int // negative without locator work
	view     wpView
	source   wpSource
	block    bool // entered another block
	adjacent bool // one block along one axis
	rebase   bool // left the locator anchor
	update   wpBlockUpdate
	near     []trackingNeighbor
	far      []int32
	pairs    []movementPair
	objects  []*Entity
}

// movementPair is another player whose pairing with the mover may change.
type movementPair struct {
	other *Session
	body  *Entity
}

// movementVisit asks one receiver to decide one pairing at one step.
type movementVisit struct {
	step int32
	far  bool // the mover drops these before it looks at the players nearby
	movementPair
}

const (
	movementRunLimit = 256
	markerWordBits   = 64
)

// at returns the position a player had when the step was handled.
func (r *movementRun) at(q *Session, step int) [3]float64 {
	if other := int(q.moveStep) - 1; other > step {
		if other == len(r.steps) {
			return r.enteringFrom
		}
		return r.steps[other].from
	}
	return q.trackingPos
}

func (r *movementRun) slotAt(j, step int) [3]float64 {
	if other := int(r.order[j]) - 1; other >= 0 && other <= step {
		return r.steps[other].to
	}
	return r.marks.pos[j]
}

func (r *movementRun) sourceAt(j, step int) *wpSource {
	if other := int(r.order[j]) - 1; other >= 0 && other <= step {
		return &r.steps[other].source
	}
	return &r.marks.peers[j].source
}

func (r *movementRun) visits(step int) []uint64 { return r.visit[step*r.words : (step+1)*r.words] }
func (r *movementRun) shifts(step int) []uint64 { return r.shift[step*r.words : (step+1)*r.words] }
func (r *movementRun) meets(step int) []uint64  { return r.meet[step*r.words : (step+1)*r.words] }

// earlier reports that the player in slot j took its step before this one.
func (r *movementRun) earlier(j, step int) bool { return r.order[j] != 0 && int(r.order[j])-1 < step }

func clearedWords(b []uint64, n int) []uint64 {
	b = slices.Grow(b[:0], n)[:n]
	clear(b)
	return b
}

// beginMovementStepOwned runs before a handler publishes a new position.
func (s *Server) beginMovementStepOwned(sess *Session, from, to [3]float64) {
	r := &s.moveRun
	if len(r.steps) == 0 {
		return
	}
	fx, fz := chunkCenterAt(from[0], from[2])
	tx, tz := chunkCenterAt(to[0], to[2])
	if sess.moveStep != 0 || fx != tx || fz != tz {
		// A second step, and one that leaves its chunk and possibly its
		// directory cell, cannot share the run.
		s.completeMovementRunOwned()
		return
	}
	r.entering, r.enteringFrom = sess, from
}

// joinMovementRunOwned adds an accepted step and reports whether its fan-out is
// postponed. Otherwise the run is complete and the caller does its own.
func (s *Server) joinMovementRunOwned(sess *Session, body *Entity, from, to [3]float64) bool {
	r := &s.moveRun
	if !r.open {
		return false
	}
	step := movementStep{sess: sess, body: body, from: from, to: to, slot: -1}
	if !s.ordinaryStepOwned(&step) {
		s.completeMovementRunOwned()
		return false
	}
	marks := s.wpMotion
	if !s.wpLocatorBar(sess) {
		marks = nil
	}
	if len(r.steps) == movementRunLimit || len(r.steps) != 0 && r.marks != marks {
		s.completeMovementRunOwned()
		if marks != nil && s.wpMotion != marks {
			return false
		}
	}
	r.entering = nil
	if len(r.steps) == 0 {
		objects, ok := s.entities.unboundTracking(r.objects[:0])
		if !ok {
			return false
		}
		r.objects, r.marks = objects, marks
	}
	k := len(r.steps)
	if k < cap(r.steps) {
		// Keep the previous row's scratch.
		r.steps = r.steps[:k+1]
		old := &r.steps[k]
		step.near, step.far, step.pairs, step.objects = old.near[:0], old.far[:0], old.pairs[:0], old.objects[:0]
		r.steps[k] = step
	} else {
		r.steps = append(r.steps, step)
	}
	sess.moveStep = int32(k + 1)
	if step.slot >= 0 {
		if len(r.order) < len(marks.peers) {
			r.order = make([]int32, len(marks.peers))
		}
		r.order[step.slot] = int32(k + 1)
	}
	return true
}

// ordinaryStepOwned accepts a step inside one chunk whose only packets to other
// players are pairings and markers.
func (s *Server) ordinaryStepOwned(st *movementStep) bool {
	q, body := st.sess, st.body
	if body == nil || q.ver.Protocol != ProtocolVersion || body.ID != q.entityID.Load() || body.javaPlayer != q ||
		body.Type != EntityTypePlayer || body.playerBodyTracker() == nil || q.directory != &s.sessions ||
		q.deferChunkPairing || q.beforeTeleportColumns != nil || len(body.Passengers) != 0 ||
		body.HasProjOwner || body.Item.ID != 0 || body.witherBar != nil || s.bus != nil && s.bus.HasSubscribers() {
		return false
	}
	fx, fz := chunkCenterAt(st.from[0], st.from[2])
	tx, tz := chunkCenterAt(st.to[0], st.to[2])
	if fx != tx || fz != tz {
		return false
	}
	if !q.active.Load() || st.from == st.to && !body.syncInit {
		return false
	}
	if !s.wpLocatorBar(q) {
		return true
	}
	s.wpDemand = true
	m := s.wpMotion
	if m == nil || !m.hasOut || m.recheck || s.wpMover != q {
		return false
	}
	i, ok := m.slot[q]
	if !ok || len(m.peers[i].byMove.words) == 0 {
		return false
	}
	a := &m.peers[i]
	view, source := s.wpMoverSnapshot(q, body)
	if a.centerChanged || !wpRegular(&view, &source) || view.id != a.view.id || view.uuid != a.view.uuid ||
		view.dimension != a.view.dimension || body.Dim != view.dimension {
		return false
	}
	if st.from == st.to {
		return view == a.view && source == a.source
	}
	if view.cx != a.view.cx || view.cz != a.view.cz || view.radius != a.view.radius || source.chunk != a.source.chunk {
		return false
	}
	st.slot, st.view, st.source = i, view, source
	st.block = source.blockPos != a.source.blockPos
	st.adjacent = st.block && wpAdjacentBlocks(a.source.blockPos, source.blockPos)
	st.rebase = !a.anchor.contains(st.to)
	return true
}

// completeMovementRunOwned does the postponed work of all steps.
func (s *Server) completeMovementRunOwned() {
	r := &s.moveRun
	count := len(r.steps)
	if count == 0 {
		return
	}
	if count == 1 && r.entering == nil {
		// Nobody else moved, so the live state is the state at this step.
		st := &r.steps[0]
		q, body, moved := st.sess, st.body, st.from != st.to
		s.clearMovementRunOwned()
		mover := s.wpMover
		s.wpMover = q
		s.refreshMovementTrackingWithEntity(q, body)
		s.refreshMovementWaypoints(q, moved)
		s.wpMover = mover
		return
	}
	if r.entering != nil {
		r.entering.moveStep = int32(count + 1)
	}
	m := r.marks
	if m != nil {
		r.words = (len(m.peers) + markerWordBits - 1) / markerWordBits
		r.visit = clearedWords(r.visit, count*r.words)
		r.shift = clearedWords(r.shift, count*r.words)
		r.meet = clearedWords(r.meet, count*r.words)
		r.moved = clearedWords(r.moved, r.words)
		for k := range r.steps {
			if i := r.steps[k].slot; i >= 0 {
				r.moved[i/markerWordBits] |= 1 << (i % markerWordBits)
			}
		}
		r.changed = r.changed[:0]
		if m.centers != 0 {
			for j := range m.peers {
				if m.peers[j].centerChanged {
					r.changed = append(r.changed, j)
				}
			}
		}
	}

	// Find every pair that any step could change. A pair listed needlessly
	// costs one more exact decision and sends nothing.
	distance := s.currentViewDistance()
	s.simulationRanges(count, 2, func(first, last int) {
		for k := first; k < last; k++ {
			s.planStepPairs(r, k, distance)
			if m != nil && r.steps[k].slot >= 0 {
				r.planStepMarkers(k)
			}
		}
	})
	s.addressMovementVisits(r, distance)

	if m == nil {
		s.simulationRanges(len(r.receivers), 4, func(first, last int) {
			for _, q := range r.receivers[first:last] {
				s.replayMovementPairs(r, q, distance)
			}
		})
	} else {
		r.shareMarkerVisits()
		// The grain keeps a short run on the owner.
		s.simulationRanges(len(m.peers), max(16, 4096/count), func(first, last int) {
			s.replayMovementReceivers(r, first, last, distance)
		})
		// A receiver outside the locator roster has pairings only.
		for _, q := range r.receivers {
			if _, ok := m.slot[q]; !ok {
				s.replayMovementPairs(r, q, distance)
			}
		}
		for k := range r.steps {
			st := &r.steps[k]
			if st.slot < 0 {
				continue
			}
			a := &m.peers[st.slot]
			a.view, a.source, m.pos[st.slot] = st.view, st.source, st.to
			if st.rebase {
				a.anchor = wpAnchorAt(st.to)
			}
		}
		s.simulationRanges(count, 4, func(first, last int) {
			for k := first; k < last; k++ {
				if r.steps[k].slot >= 0 {
					r.settleStepMarkers(k)
				}
			}
		})
		if r.broken.Swap(false) && s.wpMotion == m {
			// Some connection does not follow the index. The next tick checks
			// all of them and builds a new one.
			s.wpMotion = nil
		}
	}
	s.clearMovementRunOwned()
}

func (s *Server) clearMovementRunOwned() {
	r := &s.moveRun
	for k := range r.steps {
		st := &r.steps[k]
		st.sess.moveStep = 0
		if st.slot >= 0 {
			r.order[st.slot] = 0
		}
		clear(st.near)
		clear(st.pairs)
		clear(st.objects)
		*st = movementStep{near: st.near[:0], far: st.far[:0], pairs: st.pairs[:0], objects: st.objects[:0]}
	}
	if r.entering != nil {
		r.entering.moveStep = 0
		r.entering = nil
	}
	for _, q := range r.receivers {
		clear(q.moveVisits)
		q.moveVisits = q.moveVisits[:0]
	}
	clear(r.receivers)
	clear(r.objects)
	r.steps, r.receivers, r.objects, r.marks = r.steps[:0], r.receivers[:0], r.objects[:0], nil
}

// playerSeesBody is the pairing rule of refreshIndexedPairs for given positions.
func (s *Server) playerSeesBody(viewer *Session, from [3]float64, body *Entity, pos [3]float64, distance int) bool {
	if body.Dormant || body.javaPlayer != nil && body.javaPlayer.deathTrackingRetired ||
		viewer.state.Load() != StatePlay || viewer.deathTrackingRetired ||
		viewer.dead && viewer.deathTicks >= playerDeathTrackingAge ||
		viewer.entityID.Load() == body.ID || viewer.dimName() != body.Dim {
		return false
	}
	radius := viewer.viewRadius(distance)
	span := float64(16 * radius)
	if body.Type != EntityTypePlayer {
		span = min(span, s.trackRangeBlocks(body))
	}
	dx, dz := pos[0]-from[0], pos[2]-from[2]
	if float64(dx*dx)+float64(dz*dz) > span*span {
		return false
	}
	vx, vz := chunkCenterAt(from[0], from[2])
	cx, cz := chunkCenterAt(pos[0], pos[2])
	return chunkInTrackingView(vx, vz, radius, cx, cz) && viewer.deliveredFast([2]int{cx, cz})
}

func (s *Server) planStepPairs(r *movementRun, k, distance int) {
	st := &r.steps[k]
	span := float64(16 * distance)
	st.near, st.far = s.sessions.trackingNeighborsAt(r, k, st.sess, st.to[0], st.to[2], span, st.body.ID, st.near, st.far)
	for i := range st.near {
		peer := &st.near[i]
		body, ok := s.sessionBody(peer.q, peer.body)
		ok = ok && body.javaPlayer == peer.q
		if s.playerSeesBody(peer.q, peer.pos, st.body, st.to, distance) != peer.seesMover ||
			ok && peer.distance2 <= span*span && s.playerSeesBody(st.sess, st.to, body, peer.pos, distance) != peer.seenByMover {
			if !ok {
				body = nil
			}
			st.pairs = append(st.pairs, movementPair{peer.q, body})
		}
	}
	for _, id := range st.far {
		if body, ok := s.entities.GetPtr(id); ok && body.javaPlayer != nil {
			p := r.at(body.javaPlayer, k)
			dx, dz := st.to[0]-p[0], st.to[2]-p[2]
			if float64(dx*dx)+float64(dz*dz) > span*span {
				st.pairs = append(st.pairs, movementPair{body.javaPlayer, body})
			}
		}
	}
	for _, e := range r.objects {
		if s.pairable(st.sess, e) != st.sess.tracksEntity(e.ID) {
			st.objects = append(st.objects, e)
		}
	}
}

// addressMovementVisits sends each listed pair to both of its receivers. When
// both players moved, the pair is decided again at the other step.
func (s *Server) addressMovementVisits(r *movementRun, distance int) {
	send := func(q *Session, step int, p movementPair) {
		if p.body == nil {
			return
		}
		if len(q.moveVisits) == 0 {
			r.receivers = append(r.receivers, q)
		}
		far := false
		if st := &r.steps[step]; st.sess == q {
			span := float64(16 * distance)
			far = distance2D(r.at(p.other, step), st.to[0], st.to[2]) > span*span
		}
		q.moveVisits = append(q.moveVisits, movementVisit{int32(step), far, p})
	}
	for k := range r.steps {
		st := &r.steps[k]
		for _, p := range st.pairs {
			mover := movementPair{st.sess, st.body}
			send(p.other, k, mover)
			send(st.sess, k, p)
			if other := int(p.other.moveStep) - 1; other >= 0 && other < len(r.steps) && other != k {
				send(p.other, other, mover)
				send(st.sess, other, p)
			}
		}
		if len(st.objects) != 0 && len(st.sess.moveVisits) == 0 {
			// A row with objects alone still needs a turn.
			r.receivers = append(r.receivers, st.sess)
			st.sess.moveVisits = append(st.sess.moveVisits, movementVisit{step: int32(k)})
		}
	}
	for _, q := range r.receivers {
		if r.marks != nil {
			if j, ok := r.marks.slot[q]; ok {
				for i := range q.moveVisits {
					r.meets(int(q.moveVisits[i].step))[j/markerWordBits] |= 1 << (j % markerWordBits)
				}
			}
		}
		if len(q.moveVisits) > 1 {
			slices.SortStableFunc(q.moveVisits, func(a, b movementVisit) int {
				if c := cmp.Compare(a.step, b.step); c != 0 {
					return c
				}
				if a.other == nil || b.other == nil {
					if a.other == b.other {
						return 0
					} else if a.other == nil {
						return -1
					}
					return 1
				}
				if a.far != b.far {
					if a.far {
						return -1
					}
					return 1
				}
				// The order in which a mover's own check meets the others.
				x, y := a.other, b.other
				return cmp.Or(cmp.Compare(x.trackingCell[0], y.trackingCell[0]),
					cmp.Compare(x.trackingCell[1], y.trackingCell[1]), cmp.Compare(x.trackingSlot, y.trackingSlot))
			})
		}
	}
}

func (s *Server) visitMovementPair(r *movementRun, q *Session, v *movementVisit, distance int) {
	if v.other == nil {
		return
	}
	k := int(v.step)
	st := &r.steps[k]
	from, pos := r.at(q, k), st.to
	if st.sess == q {
		from, pos = st.to, r.at(v.other, k)
	}
	visible := s.playerSeesBody(q, from, v.body, pos, distance)
	if visible == q.tracksEntity(v.body.ID) {
		return
	}
	if visible {
		s.pairLivePlayer(q, v.body, pos[0], pos[1], pos[2])
	} else {
		s.unpairEnt(q, v.body.ID)
	}
}

// Pairing a body without a Java owner can set its shared baseline.
func (s *Server) pairStepObjects(r *movementRun, st *movementStep) {
	if len(st.objects) == 0 {
		return
	}
	r.objectMu.Lock()
	defer r.objectMu.Unlock()
	for _, e := range st.objects {
		s.evalPair(st.sess, e)
	}
}

func (s *Server) replayMovementPairs(r *movementRun, q *Session, distance int) {
	own := int(q.moveStep) - 1
	if own >= len(r.steps) {
		own = -1
	}
	for i := range q.moveVisits {
		v := &q.moveVisits[i]
		if own >= 0 && int(v.step) > own {
			s.pairStepObjects(r, &r.steps[own])
			own = -1
		}
		s.visitMovementPair(r, q, v, distance)
	}
	if own >= 0 {
		s.pairStepObjects(r, &r.steps[own])
	}
}

// planStepMarkers lists the pairs whose markers this step can change. The
// limits prove the others unchanged.
func (r *movementRun) planStepMarkers(k int) {
	st, m := &r.steps[k], r.marks
	a := &m.peers[st.slot]
	visit, shift := r.visits(k), r.shifts(k)
	for _, j := range r.changed {
		visit[j/markerWordBits] |= 1 << (j % markerWordBits)
	}
	moved := func(j int) bool {
		l := &a.limits[j]
		if r.moved[j/markerWordBits]&(1<<(j%markerWordBits)) == 0 {
			return !m.stablePairAt(l, m.pos[j], st.to)
		}
		p := r.slotAt(j, k)
		if !m.stablePairAt(l, p, st.to) {
			return true
		}
		if later := int(r.order[j]) - 1; st.rebase && later > k {
			// The other player's row still trusts the old anchor.
			return !m.stablePairAt(l, r.steps[later].to, st.to)
		}
		return false
	}
	if st.rebase {
		for j := range a.limits {
			if j == st.slot {
				continue
			}
			word, bit := j/markerWordBits, uint64(1)<<(j%markerWordBits)
			switch a.limits[j].kind {
			case wpOnChunk:
			case wpOnBlock:
				if st.adjacent {
					shift[word] |= bit
				} else if st.block {
					visit[word] |= bit
				}
			default:
				if moved(j) {
					visit[word] |= bit
				}
			}
		}
	} else {
		for i, word := range a.byMove.words {
			if st.adjacent {
				shift[i] |= word.block
			} else if st.block {
				visit[i] |= word.block
			}
			for set := word.position; set != 0; set &= set - 1 {
				if moved(i*markerWordBits + bits.TrailingZeros64(set)) {
					visit[i] |= set & -set
				}
			}
		}
	}
	visit[st.slot/markerWordBits] &^= 1 << (st.slot % markerWordBits)
	if !st.adjacent {
		return
	}
	for i, set := range shift {
		if set == 0 {
			continue
		}
		if c := a.out[i*markerWordBits+bits.TrailingZeros64(set)]; c != nil {
			next := *c
			next.lastPos = st.source.blockPos
			st.update.icon = wpMarker{style: c.style, hasColor: c.hasColor, color: c.color}
			st.update.encode(&next)
			return
		}
	}
}

// stablePairAt reports that a bearing between two positions keeps its marker.
func (m *wpMotionIndex) stablePairAt(l *wpLimit, other, pos [3]float64) bool {
	return l.kind == wpInCone && l.contains(other[0]-pos[0], other[1]-pos[1], other[2]-pos[2])
}

// shareMarkerVisits lists a pair of two moved players at both of their steps
// once either step lists it. An exact decision replaces the shared update.
func (r *movementRun) shareMarkerVisits() {
	for k := range r.steps {
		i := r.steps[k].slot
		if i < 0 {
			continue
		}
		for w, set := range r.visits(k) {
			for set &= r.moved[w]; set != 0; set &= set - 1 {
				other := int(r.order[w*markerWordBits+bits.TrailingZeros64(set)]) - 1
				r.visits(other)[i/markerWordBits] |= 1 << (i % markerWordBits)
			}
		}
	}
}

// replayMovementReceivers sends everything that a range of receivers gets.
func (s *Server) replayMovementReceivers(r *movementRun, first, last, distance int) {
	m := r.marks
	firstWord, lastWord := first/markerWordBits, (last-1)/markerWordBits
	for k := range r.steps {
		st := &r.steps[k]
		visit, shift, meet := r.visits(k), r.shifts(k), r.meets(k)
		own := st.slot >= first && st.slot < last
		if own {
			q := st.sess
			if meet[st.slot/markerWordBits]&(1<<(st.slot%markerWordBits)) != 0 {
				s.meetMovementPairs(r, q, k, distance)
			}
			s.pairStepObjects(r, st)
			s.refreshStepSources(r, st, k)
		}
		var out []*wpConn
		if st.slot >= 0 {
			out = m.peers[st.slot].out
		}
		for w := firstWord; w <= lastWord; w++ {
			set := visit[w] | shift[w] | meet[w]
			if w == firstWord {
				set &= ^uint64(0) << (first % markerWordBits)
			}
			if w == lastWord {
				set &= ^uint64(0) >> (markerWordBits - 1 - (last-1)%markerWordBits)
			}
			if own && w == st.slot/markerWordBits {
				set &^= 1 << (st.slot % markerWordBits)
			}
			for ; set != 0; set &= set - 1 {
				bit := set & -set
				j := w*markerWordBits + bits.TrailingZeros64(set)
				q := m.sessions[j]
				if meet[w]&bit != 0 {
					s.meetMovementPairs(r, q, k, distance)
				}
				if visit[w]&bit != 0 {
					view := &m.peers[j].view
					if r.earlier(j, k) {
						view = &r.steps[r.order[j]-1].view
					}
					q.wpMu.Lock()
					out[j], _ = s.wpRefreshConn(view, st.source, out[j], nil, false)
					q.wpMu.Unlock()
				} else if shift[w]&bit != 0 {
					q.wpMu.Lock()
					if !st.update.sendEncoded(s, q, out[j], &st.source, m.peers[st.slot].source.blockPos) {
						view := &m.peers[j].view
						if r.earlier(j, k) {
							view = &r.steps[r.order[j]-1].view
						}
						out[j], _ = s.wpRefreshConn(view, st.source, out[j], nil, false)
						r.broken.Store(true)
					}
					q.wpMu.Unlock()
				}
			}
		}
	}
}

func (s *Server) meetMovementPairs(r *movementRun, q *Session, step, distance int) {
	for i := range q.moveVisits {
		if v := &q.moveVisits[i]; int(v.step) == step {
			s.visitMovementPair(r, q, v, distance)
		} else if int(v.step) > step {
			return
		}
	}
}

// refreshStepSources decides what the mover itself sees after its step.
func (s *Server) refreshStepSources(r *movementRun, st *movementStep, k int) {
	m, q := r.marks, st.sess
	locked := false
	for w, set := range r.visits(k) {
		for ; set != 0; set &= set - 1 {
			if !locked {
				locked = true
				q.wpMu.Lock()
			}
			from := w*markerWordBits + bits.TrailingZeros64(set)
			out := m.peers[from].out
			out[st.slot], _ = s.wpRefreshConn(&st.view, *r.sourceAt(from, k), out[st.slot], nil, false)
		}
	}
	if locked {
		q.wpMu.Unlock()
	}
}

// settleStepMarkers renews the limits of the listed pairs after all markers and
// positions are final. The earlier of two steps settles their pair for both.
func (r *movementRun) settleStepMarkers(k int) {
	m, st := r.marks, &r.steps[k]
	i := st.slot
	a := &m.peers[i]
	visit := r.visits(k)
	for w, set := range visit {
		for ; set != 0; set &= set - 1 {
			j := w*markerWordBits + bits.TrailingZeros64(set)
			if r.earlier(j, k) {
				continue
			}
			b := &m.peers[j]
			ab, ba, ok := wpJoinLimits(wpMotionLimit(a, b, a.out[j]), wpMotionLimit(b, a, b.out[i]))
			if !ok {
				r.broken.Store(true)
			}
			a.limits[j], b.limits[i] = ab, ba
			a.shareMotionKinds(i, j, b)
		}
	}
	if !st.rebase {
		return
	}
	for j := range a.limits {
		if j == i || visit[j/markerWordBits]&(1<<(j%markerWordBits)) != 0 || a.limits[j].kind != wpInCone ||
			r.earlier(j, k) && r.steps[r.order[j]-1].rebase {
			continue
		}
		a.shareMotionKinds(i, j, &m.peers[j])
	}
}
