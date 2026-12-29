package server

import "sync"

// One bit per column in an 8x8 tile. A nearby player can have hundreds
// of queued columns. Store a single entry per occupied tile and only
// visit tiles that can contain recipients. Coordinates use floor
// division for negative positions, just like chunk keys.
type tileOccupant struct {
	q    *Session
	mask uint64
}

type columnTileBucket struct {
	items []tileOccupant
	index map[*Session]int
}

type columnAudience struct {
	mu          sync.RWMutex
	members     int
	tiles       map[[2]int]*columnTileBucket
	unpublished map[*Session]struct{}
}

func columnTile(key [2]int) ([2]int, uint64) {
	x, z := key[0], key[1]
	return [2]int{x >> 3, z >> 3}, uint64(1) << uint((x&7)<<3|z&7)
}

// Membership changes use the same session lock as window publication.
// Always take sentMu before mu. Readers release mu before checking
// the session's current dimension, protocol state or delivery bits.
func (a *columnAudience) attach(q *Session, on bool) {
	q.sentMu.Lock()
	defer q.sentMu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	if on {
		a.members++
		q.audience = a
		// A session may already have columns at registration. Include it
		// conservatively until its first ordinary window publication.
		if a.unpublished == nil {
			a.unpublished = make(map[*Session]struct{})
		}
		a.unpublished[q] = struct{}{}
	} else {
		a.dropLocked(q)
		delete(a.unpublished, q)
		a.members--
		q.audience = nil
	}
}

func (a *columnAudience) addLocked(q *Session, k [2]int) {
	tile, bit := columnTile(k)
	bucket := a.tiles[tile]
	if bucket == nil {
		if a.tiles == nil {
			a.tiles = make(map[[2]int]*columnTileBucket)
		}
		bucket = &columnTileBucket{index: make(map[*Session]int)}
		a.tiles[tile] = bucket
	}
	if idx, ok := bucket.index[q]; ok {
		bucket.items[idx].mask |= bit
		return
	}
	bucket.index[q] = len(bucket.items)
	bucket.items = append(bucket.items, tileOccupant{q: q, mask: bit})
}

// Called under sentMu after adding every new key. A delivered column
// belongs to the queued set until it is forgotten. Leave a nonstandard
// pre-existing window on the conservative path until that holds.
func (q *Session) publishColumnsLocked(fresh [][2]int) {
	a := q.audience
	if a == nil || len(fresh) == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, first := a.unpublished[q]; first {
		for k, seen := range q.sent {
			if seen && !q.queued[k] {
				return
			}
		}
		for k, present := range q.queued {
			if present {
				a.addLocked(q, k)
			}
		}
		delete(a.unpublished, q)
		return
	}
	for _, k := range fresh {
		a.addLocked(q, k)
	}
}

func (a *columnAudience) removeLocked(q *Session, k [2]int) {
	tile, bit := columnTile(k)
	bucket := a.tiles[tile]
	if bucket == nil {
		return
	}
	idx, ok := bucket.index[q]
	if !ok {
		return
	}
	if rest := bucket.items[idx].mask &^ bit; rest != 0 {
		bucket.items[idx].mask = rest
		return
	}
	last := len(bucket.items) - 1
	if idx != last {
		moved := bucket.items[last]
		bucket.items[idx] = moved
		bucket.index[moved.q] = idx
	}
	bucket.items[last] = tileOccupant{}
	bucket.items = bucket.items[:last]
	delete(bucket.index, q)
	if len(bucket.items) == 0 {
		delete(a.tiles, tile)
		return
	}
	if cap(bucket.items) > 256 && len(bucket.items) < cap(bucket.items)/4 {
		bucket.items = append([]tileOccupant(nil), bucket.items...)
	}
}

func (q *Session) forgetColumnLocked(k [2]int) {
	if a := q.audience; a != nil {
		a.mu.Lock()
		a.removeLocked(q, k)
		a.mu.Unlock()
	}
}

func (a *columnAudience) dropLocked(q *Session) {
	for k := range q.queued {
		a.removeLocked(q, k)
	}
}

// Reset precedes a replacement window. The old and new positions can
// be in different dimensions even if the column numbers are identical.
func (q *Session) resetAudienceLocked() {
	if a := q.audience; a != nil {
		a.mu.Lock()
		a.dropLocked(q)
		a.unpublished[q] = struct{}{}
		a.mu.Unlock()
	}
}

// Callers recheck the actual queue or delivery state. No membership
// or window lock is held during encoding, backpressure or disconnect.
func (a *columnAudience) candidates(cx, cz int, dst []*Session) ([]*Session, bool) {
	tile, bit := columnTile([2]int{cx, cz})
	a.mu.RLock()
	defer a.mu.RUnlock()
	bucket := a.tiles[tile]
	possible := len(a.unpublished)
	if bucket != nil {
		possible += len(bucket.items)
	}
	// A crowd can occupy the same column. At high density iterating the
	// existing directory avoids copying most sessions into a new slice.
	if possible > 64 && possible >= a.members/2 {
		return dst, false
	}
	if bucket != nil {
		for _, o := range bucket.items {
			if o.mask&bit != 0 {
				dst = append(dst, o.q)
			}
		}
	}
	for q := range a.unpublished {
		dst = append(dst, q)
	}
	return dst, true
}

// Small audiences finish on the caller with stack scratch. For a
// crowd, return an immutable membership snapshot or a detached list
// to partition. Never expose the scratch or hold the audience lock
// during a send.
const columnLaneSize = 128

func (d *sessionDirectory) routeColumn(cx, cz int, send func(*Session)) []*Session {
	var local [256]*Session
	viewers, indexed := d.columns.candidates(cx, cz, local[:0])
	if !indexed {
		all := d.connectionsInOrder()
		if len(all) >= 2*columnLaneSize {
			return all
		}
		viewers = all
	} else if len(viewers) >= 2*columnLaneSize {
		return append([]*Session(nil), viewers...)
	}
	for _, q := range viewers {
		send(q)
	}
	return nil
}

func (d *sessionDirectory) visitColumn(cx, cz int, send func(*Session)) {
	for _, q := range d.routeColumn(cx, cz, send) {
		send(q)
	}
}
