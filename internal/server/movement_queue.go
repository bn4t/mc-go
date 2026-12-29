package server

import (
	"sync"
	"time"

	"mc-go/internal/protocol"
)

// A Java reader waits for the commit of a movement and, if already
// buffered, its trailing empty tick boundary. The first reader takes
// simulation ownership for a bounded prefix of the waiting readers.
// No dedicated goroutine, delay to fill a batch, or extra input backlog
// per connection.
type movementQueue struct {
	mu         sync.Mutex
	head, tail *movementRequest
	free       sync.Pool
	prep       [movementGroupSize]movementTerrainPrep // simulation-owned scratch
}

type movementRequest struct {
	session *Session
	packet  protocol.Packet
	handle  playHandler
	next    *movementRequest // queue.mu
	turn    chan bool        // true to run the next batch, false when committed
}

const (
	movementGroupSize = 64
	movementGroupTime = 2 * time.Millisecond
)

func (q *movementQueue) submit(s *Server, sess *Session, p protocol.Packet, h playHandler) {
	r, _ := q.free.Get().(*movementRequest)
	if r == nil {
		r = &movementRequest{turn: make(chan bool, 1)}
	}
	r.session, r.packet, r.handle = sess, p, h
	q.mu.Lock()
	lead := q.head == nil
	if lead {
		q.head = r
	} else {
		q.tail.next = r
	}
	q.tail = r
	q.mu.Unlock()
	if lead || <-r.turn {
		q.process(s)
	}
	r.session, r.packet, r.handle, r.next = nil, protocol.Packet{}, nil, nil
	q.free.Put(r)
}

// Take the gameplay lock first. This lets other readers join the
// same group while a world tick or general action is still running.
// Appending readers may only change the tail link after the snapshot.
func (q *movementQueue) process(s *Server) {
	s.simulation.mu.Lock()
	var group [movementGroupSize]*movementRequest
	n := 0
	q.mu.Lock()
	for p := q.head; p != nil && n < len(group); p = p.next {
		group[n] = p
		n++
	}
	q.mu.Unlock()

	used, packets := 0, 0
	defer func() {
		s.simulation.mu.Unlock()
		q.finish(group[:used])
	}()
	start := time.Now()
	s.prepareMovementGroup(group[:n])
	planned := s.planMovementMarkers(group[:n])
	for seq, r := range group[:n] {
		planned = s.selectMovementMarkers(planned, seq)
		used++
		s.simulationStepPacketOwned(r.session, r.session, r.packet, r.handle)
		if planned != nil {
			planned.group.current = nil
			if planned.recheck {
				planned = nil
			}
		}
		packets++
		if packets < movementGroupSize && r.packet.ID != IDPlayClientTickEndSB &&
			time.Since(start) < movementGroupTime && s.finishBufferedMovement(r.session) {
			packets++
		}
		// Yield between complete actions. A slow hook can still exceed the
		// budget by itself, just as it can on the direct path.
		if used < n && (packets >= movementGroupSize || time.Since(start) >= movementGroupTime) {
			break
		}
	}
}

// The submitting reader is blocked until finish. Handle at most one
// immediately following empty tick boundary while we own its reader,
// without waiting for input or skipping an intervening action. Even in
// this case the move runs all of its deferred work and flushes first.
func (s *Server) finishBufferedMovement(q *Session) bool {
	if q.pr == nil || q.profile == nil || q.ver.Protocol != ProtocolVersion || q.state.Load() != StatePlay || q.gone() {
		return false
	}
	const id = IDPlayClientTickEndSB
	h, registered := q.profile.playHandler(id)
	if !registered || !q.pr.TakeBufferedEmpty(id) {
		return false
	}
	s.simulationStepPacketOwned(q, q, protocol.Packet{ID: id}, h)
	return true
}

// Detach before notifying. A woken reader can immediately reuse its
// ticket and packet storage. The leader always executes its own request.
func (q *movementQueue) finish(committed []*movementRequest) {
	q.mu.Lock()
	head := committed[len(committed)-1].next
	q.head = head
	if head == nil {
		q.tail = nil
	}
	q.mu.Unlock()
	for _, r := range committed[1:] {
		r.turn <- false
	}
	// Wake the next leader last. Each wakeup displaces the previous one from
	// the scheduler's next slot, so an earlier leader would wait behind this
	// whole group and every runnable writer while the queue stands still.
	if head != nil {
		head.turn <- true
	}
}
