package server

import (
	"cmp"
	"math"
	"slices"
	"sync"
	"sync/atomic"
)

// A session has two distinct neighbourhoods. Cells supply possible new
// pairings. Existing viewers must also be visited after long teleports.
// These indexes are conservative. Protocol state, dimension, exact range
// and column delivery still determine visibility.
type sessionDirectory struct {
	entries       sync.Map
	members       atomic.Pointer[sessionMembership]
	columns       columnAudience
	attached      atomic.Int64
	membership    sync.Mutex
	mu            sync.RWMutex
	cells         map[[2]int][]trackingLocation
	viewers       map[int32]map[*Session]struct{}
	unusedViewers atomic.Pointer[pairedViewers]
	bodies        map[int32]*Session
	lastPairSlot  uint64
}

func (d *sessionDirectory) Load(key any) (any, bool) { return d.entries.Load(key) }

// Membership changes invalidate the list even while another reader
// builds it. That reader can finish its own traversal but has no way to
// publish into the next generation. A scan holds no session or directory
// locks while calling its visitor. Only membership is shared across scans.
// Protocol state, admission, name and position can change independently.
type sessionMembership struct {
	scan, order sync.Once
	entries     []sessionMember
	ordered     []*Session
}
type sessionMember struct {
	key    any
	player *Session
}

func (d *sessionDirectory) snapshot() *sessionMembership {
	m := d.members.Load()
	if m == nil {
		return nil
	}
	m.scan.Do(func() {
		d.entries.Range(func(k, v any) bool {
			m.entries = append(m.entries, sessionMember{k, v.(*Session)})
			return true
		})
	})
	return m
}

func (d *sessionDirectory) Range(f func(key, value any) bool) {
	m := d.snapshot()
	if m == nil {
		return
	}
	for _, e := range m.entries {
		if !f(e.key, e.player) {
			return
		}
	}
}

func (d *sessionDirectory) connectionsInOrder() []*Session {
	m := d.snapshot()
	if m == nil {
		return nil
	}
	m.order.Do(func() {
		m.ordered = make([]*Session, len(m.entries))
		for i, e := range m.entries {
			m.ordered[i] = e.player
		}
		slices.SortFunc(m.ordered, func(a, b *Session) int { return cmp.Compare(a.id, b.id) })
	})
	return m.ordered
}

func (d *sessionDirectory) Store(key, value any) {
	d.membership.Lock()
	defer d.membership.Unlock()
	if old, ok := d.entries.Load(key); ok {
		if old == value {
			return
		}
		d.entries.Delete(key)
		d.members.Store(new(sessionMembership))
		d.attach(old.(*Session), false)
	}
	d.attach(value.(*Session), true)
	d.entries.Store(key, value)
	d.members.Store(new(sessionMembership))
}

func (d *sessionDirectory) Delete(key any) {
	d.membership.Lock()
	defer d.membership.Unlock()
	if old, ok := d.entries.LoadAndDelete(key); ok {
		d.members.Store(new(sessionMembership))
		d.attach(old.(*Session), false)
	}
}

// Registration holds both locks that guard the directory pointer.
// Coordinates and pairings can then change under their individual locks.
// Never lock a session or enqueue packets while holding d.mu.
func (d *sessionDirectory) attach(q *Session, on bool) {
	d.columns.attach(q, on)
	q.posMu.Lock()
	defer q.posMu.Unlock()
	q.trackMu.Lock()
	defer q.trackMu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	if on {
		if q.directory == nil {
			d.attached.Add(1)
		}
		q.directory = d
		// Never recycle a slot. After exhaustion every new registration
		// uses the original maps, as do distant registration numbers.
		if d.lastPairSlot != ^uint64(0) {
			d.lastPairSlot++
			q.pairHints.slot = d.lastPairSlot
		}
		q.trackingPos = [3]float64{q.px, q.py, q.pz}
		d.bindBodyLocked(q, q.entityID.Load())
		d.addLocked(q, trackingCell(q.px, q.pz))
	} else {
		if q.directory == d {
			d.attached.Add(-1)
		}
		q.directory = nil
		d.bindBodyLocked(q, 0)
		d.removeLocked(q)
	}
	for id := range q.trackedEnts {
		d.observeLocked(q, id, on)
	}
	if !on {
		q.pairHints = trackingHints{}
	}
}

// The session can lose its current body on reconfiguration. Only
// the old owner may remove a binding when entity IDs are reused.
func (d *sessionDirectory) bindBodyLocked(q *Session, after int32) {
	before := q.trackedBodyID
	if before == after && q.pairHints.bound {
		return
	}
	q.pairHints.unbind()
	q.trackedBodyID = after
	if before != 0 && d.bodies[before] == q {
		delete(d.bodies, before)
	}
	if after != 0 {
		if d.bodies == nil {
			d.bodies = make(map[int32]*Session)
		}
		if previous := d.bodies[after]; previous != nil {
			previous.pairHints.unbind()
		}
		d.bodies[after] = q
		q.pairHints.bound = true
		for viewer := range d.viewers[after] {
			q.pairHints.set(viewer.pairHints.slot, true)
		}
	}
}

func (q *Session) setEntityID(id int32) {
	// Serialize attachment, detachment and a replacement with the same
	// session lock as position changes. Neutral records have no directory.
	q.posMu.Lock()
	defer q.posMu.Unlock()
	q.playerRecord.setEntityID(id)
	if d := q.directory; d != nil {
		d.mu.Lock()
		d.bindBodyLocked(q, id)
		d.mu.Unlock()
	}
}

// Verify both sides of the binding. The entries map owns registration,
// including the interval between detachment and late disconnect cleanup.
func (d *sessionDirectory) bodyOwner(id int32) *Session {
	d.mu.RLock()
	q := d.bodies[id]
	d.mu.RUnlock()
	if q != nil && q.entityID.Load() == id {
		if current, ok := d.entries.Load(q.id); ok && current == q {
			return q
		}
	}
	return nil
}

func trackingCell(x, z float64) [2]int {
	return [2]int{int(math.Floor(x / 64)), int(math.Floor(z / 64))}
}

// Keep the horizontal coordinates next to one another. Rejecting a
// distant candidate then needs no reads from that connection's state.
// trackingSlot is the reverse index, valid while the directory is bound.
type trackingLocation struct {
	player *Session
	x, z   float64
}

func (d *sessionDirectory) addLocked(q *Session, cell [2]int) {
	if d.cells == nil {
		d.cells = make(map[[2]int][]trackingLocation)
	}
	points := d.cells[cell]
	if q.trackingSlot < len(points) && points[q.trackingSlot].player == q {
		return
	}
	q.trackingCell, q.trackingSlot = cell, len(points)
	d.cells[cell] = append(points, trackingLocation{player: q, x: q.trackingPos[0], z: q.trackingPos[2]})
}

func (d *sessionDirectory) removeLocked(q *Session) {
	cell, slot := q.trackingCell, q.trackingSlot
	points := d.cells[cell]
	if slot >= len(points) || points[slot].player != q {
		return
	}
	last := len(points) - 1
	if last == 0 {
		delete(d.cells, cell)
		return
	}
	if slot != last {
		points[slot] = points[last]
		points[slot].player.trackingSlot = slot
	}
	points[last] = trackingLocation{}
	points = points[:last]
	if cap(points) > 256 && len(points) < cap(points)/4 {
		points = append([]trackingLocation(nil), points...)
	}
	d.cells[cell] = points
}

// Called under posMu. The common case stays in the current cell.
func (d *sessionDirectory) move(q *Session, x, y, z float64) {
	next := trackingCell(x, z)
	d.mu.Lock()
	q.trackingPos = [3]float64{x, y, z}
	if next != q.trackingCell {
		d.removeLocked(q)
		d.addLocked(q, next)
	} else {
		p := &d.cells[next][q.trackingSlot]
		p.x, p.z = x, z
	}
	d.mu.Unlock()
}

func (d *sessionDirectory) observeLocked(q *Session, id int32, on bool) {
	if owner := d.bodies[id]; owner != nil {
		owner.pairHints.set(q.pairHints.slot, on)
	}
	if on {
		if d.viewers == nil {
			d.viewers = make(map[int32]map[*Session]struct{})
		}
		if d.viewers[id] == nil {
			d.viewers[id] = make(map[*Session]struct{})
		}
		d.viewers[id][q] = struct{}{}
		return
	}
	delete(d.viewers[id], q)
	if len(d.viewers[id]) == 0 {
		delete(d.viewers, id)
	}
}

func (d *sessionDirectory) observe(q *Session, id int32, on bool) {
	d.mu.Lock()
	d.observeLocked(q, id, on)
	d.mu.Unlock()
}

func (q *Session) clearTracked() {
	q.trackMu.Lock()
	defer q.trackMu.Unlock()
	if d := q.directory; d != nil {
		d.mu.Lock()
		for id := range q.trackedEnts {
			d.observeLocked(q, id, false)
		}
		d.mu.Unlock()
	}
	q.trackedEnts = nil
	q.trackedBars = nil
}

func (d *sessionDirectory) viewersOf(id int32, dst []*Session) []*Session {
	d.mu.RLock()
	dst = slices.Grow(dst, len(d.viewers[id]))
	for q := range d.viewers[id] {
		dst = append(dst, q)
	}
	d.mu.RUnlock()
	return dst
}

// Reuse one backing array across absolute updates. Each caller has
// exclusive access, including during concurrent or nested broadcasts.
// No session references survive the return of the array.
type pairedViewers struct{ list []*Session }

func (d *sessionDirectory) takePairedViewers(id int32) *pairedViewers {
	a := d.unusedViewers.Swap(nil)
	if a == nil {
		a = &pairedViewers{}
	}
	a.list = d.viewersOf(id, a.list[:0])
	return a
}

func (d *sessionDirectory) releasePairedViewers(a *pairedViewers) {
	clear(a.list)
	a.list = a.list[:0]
	d.unusedViewers.CompareAndSwap(nil, a)
}

type trackingNeighbor struct {
	q                      *Session
	pos                    [3]float64
	distance2              float64
	body                   int32
	seesMover, seenByMover bool
}

func distance2D(pos [3]float64, x, z float64) float64 {
	dx, dz := pos[0]-x, pos[2]-z
	return float64(dx*dx) + float64(dz*dz)
}

// Positions for both directions come from one directory read. Keep
// every former viewer outside the search circle and identify previously
// paired bodies the mover must recheck after a teleport. Lock order is
// the same as setTracked. No delivery or entity work under either lock.
func (d *sessionDirectory) trackingNeighbors(mover *Session, x, z, span float64, id int32, near []trackingNeighbor, old []int32) ([]trackingNeighbor, []int32) {
	return d.trackingNeighborsAt(nil, 0, mover, x, z, span, id, near, old)
}

// trackingNeighborsAt reads the positions at one step of a movement run. A run
// keeps every player inside its cell. Without a run they are the live ones.
func (d *sessionDirectory) trackingNeighborsAt(run *movementRun, step int, mover *Session, x, z, span float64, id int32, near []trackingNeighbor, old []int32) ([]trackingNeighbor, []int32) {
	lo, hi := trackingCell(x-span, z-span), trackingCell(x+span, z+span)
	limit := span * span
	mover.trackMu.Lock()
	defer mover.trackMu.Unlock()
	d.mu.RLock()
	defer d.mu.RUnlock()
	watchers := d.viewers[id]
	missingViewers, missingBodies := len(watchers), len(mover.trackedEnts)
	var slot uint64
	if mover.directory == d {
		slot = mover.pairHints.slot
	}
	direct := slot != 0 && mover.trackedBodyID == id && mover.pairHints.bound
	position := func(q *Session) [3]float64 {
		if run != nil {
			return run.at(q, step)
		}
		return q.trackingPos
	}
	add := func(q *Session, pos [3]float64, distance2 float64, watching bool) {
		paired, known := q.pairHints.test(slot)
		if !known {
			_, paired = mover.trackedEnts[q.trackedBodyID]
		}
		if watching {
			missingViewers--
		}
		// A stale body can still carry an ID now owned by another
		// player. Only the current owner accounts for a unique ID.
		if paired && q.pairHints.bound && distance2 <= limit {
			missingBodies--
		}
		near = append(near, trackingNeighbor{q: q, pos: pos, distance2: distance2, body: q.trackedBodyID, seesMover: watching, seenByMover: paired})
	}
	for cx := lo[0]; cx <= hi[0]; cx++ {
		for cz := lo[1]; cz <= hi[1]; cz++ {
			for _, entry := range d.cells[[2]int{cx, cz}] {
				q := entry.player
				pos := [3]float64{entry.x, q.trackingPos[1], entry.z}
				if run != nil && int(q.moveStep) > step+1 {
					pos = run.at(q, step)
				}
				dx, dz := pos[0]-x, pos[2]-z
				if d2 := float64(dx*dx) + float64(dz*dz); q != mover && d2 <= limit {
					watching, known := false, false
					if direct {
						watching, known = mover.pairHints.test(q.pairHints.slot)
					}
					if !known {
						_, watching = watchers[q]
					}
					add(q, pos, d2, watching)
				}
			}
		}
	}
	// Skip a reverse scan only when the near rows have accounted
	// for every entry. A teleport, a mob or a detached body can leave
	// an entry outside the cells visited above.
	if missingViewers != 0 {
		for q := range watchers {
			if q == mover {
				continue
			}
			pos := position(q)
			if d2 := distance2D(pos, x, z); d2 > limit {
				add(q, pos, d2, true)
			}
		}
	}
	if missingBodies != 0 {
		for seen := range mover.trackedEnts {
			if owner := d.bodies[seen]; owner == nil || distance2D(position(owner), x, z) > limit {
				old = append(old, seen)
			}
		}
	}
	return near, old
}

func (d *sessionDirectory) nearby(x, z, span float64, body int32, dst []*Session) []*Session {
	minCell, maxCell := trackingCell(x-span, z-span), trackingCell(x+span, z+span)
	d.mu.RLock()
	for cx := minCell[0]; cx <= maxCell[0]; cx++ {
		for cz := minCell[1]; cz <= maxCell[1]; cz++ {
			for _, entry := range d.cells[[2]int{cx, cz}] {
				dst = append(dst, entry.player)
			}
		}
	}
	for q := range d.viewers[body] {
		c := q.trackingCell
		if c[0] < minCell[0] || c[0] > maxCell[0] || c[1] < minCell[1] || c[1] > maxCell[1] {
			dst = append(dst, q)
		}
	}
	d.mu.RUnlock()
	return dst
}

// nearbyWithin appends every registered session whose tracked horizontal
// coordinates lie within span blocks of (x, z), without scanning distant cells.
func (d *sessionDirectory) nearbyWithin(x, z, span float64, dst []*Session) []*Session {
	minCell, maxCell := trackingCell(x-span, z-span), trackingCell(x+span, z+span)
	limit := span * span
	d.mu.RLock()
	for cx := minCell[0]; cx <= maxCell[0]; cx++ {
		for cz := minCell[1]; cz <= maxCell[1]; cz++ {
			for _, entry := range d.cells[[2]int{cx, cz}] {
				dx, dz := entry.x-x, entry.z-z
				if float64(dx*dx)+float64(dz*dz) <= limit {
					dst = append(dst, entry.player)
				}
			}
		}
	}
	d.mu.RUnlock()
	return dst
}
