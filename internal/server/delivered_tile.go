package server

// A viewer rechecks the same few columns on many movements between
// chunk batches. Keep four recent 8x8 delivery masks in the session.
// Aliased tiles only evict hints. A miss always consults the full map.
// The queued column audience cannot answer whether a batch was sent.
type deliveredTile struct {
	key  [2]int
	mask uint64
}

func (q *Session) deliveryTile(k [2]int) (*deliveredTile, [2]int, uint64) {
	tile, bit := columnTile(k)
	return &q.delivered[(tile[0]&1)<<1|tile[1]&1], tile, bit
}

func (q *Session) setDeliveredLocked(k [2]int, sent bool) {
	t, key, bit := q.deliveryTile(k)
	if !sent {
		if t.key == key && t.mask&bit != 0 {
			t.mask &^= bit
			snap := q.delivered
			q.deliveredSnap.Store(&snap)
		}
		delete(q.sent, k)
		return
	}
	q.sent[k] = true
	if t.key != key {
		*t = deliveredTile{key: key}
	}
	if t.mask&bit == 0 {
		t.mask |= bit
		snap := q.delivered
		q.deliveredSnap.Store(&snap)
	} else if q.deliveredSnap.Load() == nil {
		snap := q.delivered
		q.deliveredSnap.Store(&snap)
	}
}

func (q *Session) deliveredLocked(k [2]int) bool {
	t, key, bit := q.deliveryTile(k)
	return t.key == key && t.mask&bit != 0 || q.sent[k]
}

func deliveredInSnap(snap *[4]deliveredTile, k [2]int) bool {
	tile, bit := columnTile(k)
	t := &snap[(tile[0]&1)<<1|tile[1]&1]
	return t.key == tile && t.mask&bit != 0
}

func (q *Session) deliveredFast(k [2]int) bool {
	if snap := q.deliveredSnap.Load(); snap != nil && deliveredInSnap(snap, k) {
		return true
	}
	q.sentMu.Lock()
	ok := q.deliveredLocked(k)
	q.sentMu.Unlock()
	return ok
}
