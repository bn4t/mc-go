package server

import (
	"sync"
	"time"
)

// One timer per server. Only the first deferred packet per recipient
// needs to touch the schedule. Detach the list before locking any queue.
type trackingWriteSchedule struct {
	mu      sync.Mutex
	active  bool
	pending []*Session
}

func (s *Server) startTrackingWrites() func() {
	if s.TrackingWriteInterval <= 0 {
		return func() {}
	}
	timer := time.NewTicker(min(20*time.Millisecond, s.TrackingWriteInterval))
	stop, done := make(chan struct{}), make(chan struct{})
	w := &s.trackingWrites
	w.mu.Lock()
	w.active = true
	w.mu.Unlock()
	go func() {
		defer close(done)
		defer timer.Stop()
		var reuse []*Session
		for {
			select {
			case <-stop:
				w.publish(nil, true)
				return
			case <-timer.C:
				reuse = w.publish(reuse, false)
			}
		}
	}()
	return func() { close(stop); <-done }
}

func (w *trackingWriteSchedule) publish(reuse []*Session, last bool) []*Session {
	w.mu.Lock()
	list := w.pending
	w.pending = reuse
	if last {
		w.active = false
	}
	w.mu.Unlock()
	for _, q := range list {
		q.outMu.Lock()
		q.releaseTrackingLocked()
		q.trackingListed = false
		q.outMu.Unlock()
	}
	clear(list)
	return list[:0]
}

// Called under outMu. The session can appear only once across the
// scheduled and detached lists, even across synchronous early flushes.
func (w *trackingWriteSchedule) schedule(q *Session) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.active {
		return false
	}
	w.pending = append(w.pending, q)
	q.trackingListed = true
	return true
}

// A packet can wait in the tail only on a queue with overflow pages.
func (q *Session) deferrable(p *sendPkt) bool {
	return q.outPacketLimit > outboundPageSize && cap(q.sendCh) >= outboundPageSize && q.outByteLimit >= 128*1024 && !p.playOnly && q.plainPlayPacket(p)
}

func (q *Session) deferTracking(p *sendPkt) bool {
	if !q.deferrable(p) || len(p.data) > 512 {
		return false
	}
	ids := &q.ver.IDs
	switch p.id {
	case ids.PlayWaypoint, ids.PlayMoveEntityPos, ids.PlayMoveEntityPosRot, ids.PlayMoveEntityRot, ids.PlayRotateHead:
		return true
	}
	return false
}

// This is the tail of the ordinary FIFO. The byte and packet budgets
// include every entry here from admission through the actual write.
// All other packets (including receipts and close) release this tail
// before entering the queue. It never holds a future or notification.
func (q *Session) admitOutboundLocked(p sendPkt) bool {
	if s := q.server; s != nil && q.deferrable(&p) &&
		(s.TrackingWriteInterval > 0 && q.deferTracking(&p) && (q.trackingListed || s.trackingWrites.schedule(q)) ||
			s.outboundHold.accepts(q, &p) && (q.holdListed || s.outboundHold.list(q))) {
		if q.trackingPending == nil {
			q.trackingPending = make([]sendPkt, 0, 8)
		}
		q.trackingPending = append(q.trackingPending, p)
		if len(q.trackingPending) == maxPlayWriteGroup {
			q.releaseTrackingLocked()
		}
		return true
	}
	if len(q.trackingPending) > 0 {
		q.releaseTrackingLocked()
	}
	return q.pushOutboundLocked(p)
}

func (q *Session) releaseTrackingLocked() {
	for _, p := range q.trackingPending {
		// Only queues with overflow pages can enter this path. All
		// budgets were checked before admission.
		q.pushOutboundLocked(p)
	}
	clear(q.trackingPending)
	q.trackingPending = q.trackingPending[:0]
}

func (q *Session) discardTrackingLocked() {
	for _, p := range q.trackingPending {
		q.outBytes -= p.charge
	}
	q.outPackets -= len(q.trackingPending)
	clear(q.trackingPending)
	q.trackingPending = nil
}
