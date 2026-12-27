package server

import (
	"sync"
	"time"

	"mc-go/internal/protocol"
)

// A Java reader submits one packet and waits for its commit before
// reading the next one. The first reader takes simulation ownership for
// a bounded prefix of the waiting readers. No dedicated goroutine, delay
// to fill a batch, or extra input backlog per connection.
type movementQueue struct {
	mu         sync.Mutex
	head, tail *movementRequest
	free       sync.Pool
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

	used := 0
	defer func() {
		s.simulation.mu.Unlock()
		q.finish(group[:used])
	}()
	start := time.Now()
	planned := s.planMovementMarkers(group[:n])
	for seq, r := range group[:n] {
		planned = s.selectMovementMarkers(planned, seq)
		used++
		s.simulationStepOwned(r.session, func() {
			if r.session.state.Load() == StatePlay {
				r.handle(s, r.session, r.packet)
			}
		})
		if planned != nil {
			planned.group.current = nil
		}
		// Yield between complete actions. A slow hook can still exceed the
		// budget by itself, just as it can on the direct path.
		if used < n && time.Since(start) >= movementGroupTime {
			break
		}
	}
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
	if head != nil {
		head.turn <- true
	}
	for _, r := range committed[1:] {
		r.turn <- false
	}
}
