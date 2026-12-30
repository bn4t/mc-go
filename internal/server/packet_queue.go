package server

import (
	"slices"
	"sync"
	"time"

	"mc-go/internal/protocol"
)

// packetQueue holds gameplay packets until the next player frame. Vanilla 26.2
// appends them to one server-wide queue and handles all of it, in arrival
// order, directly before each tick. A connection reader therefore never waits
// for gameplay, and one frame wakes no reader however many players moved.
//
// Vanilla does not bound the queue. Here a connection that gets more than
// maxQueuedPackets or maxQueuedPacketBytes ahead waits for the next frame.
//
// Vanilla also drains without a time limit and ticks late under overload. Here
// the drain ends when the frame's time is used up. The remaining packets keep
// their order and go first in the next frame, so a crowd that sends more than
// the server can handle sees input delay instead of a falling tick rate.
type packetQueue struct {
	mu       sync.Mutex
	open     bool           // the game loop will complete further frames
	pending  []queuedPacket // pending[:head] is already handled
	head     int
	tickWork time.Duration                        // last frame without its drain, simulation-owned
	prep     [packetGroupSize]movementTerrainPrep // simulation-owned scratch
	left     [packetGroupSize]int32               // simulation-owned scratch
	pass     uint32                               // simulation-owned
}

type queuedPacket struct {
	session *Session
	packet  protocol.Packet
	handle  playHandler
	epoch   uint32
	turn    chan struct{} // closed in place of handling a packet
}

// queuedInput is a session's share of the queue, guarded by packetQueue.mu.
type queuedInput struct {
	packets, bytes int
	room           chan struct{} // set while the reader waits
}

const (
	// One group plans its terrain reads together and chooses its order.
	packetGroupSize      = 512
	packetTimeCheck      = 32 // packets handled between looks at the clock
	maxQueuedPackets     = 4096
	maxQueuedPacketBytes = 4 << 20
)

// submit reports whether the queue took the packet. Decoded packets own their
// bytes, so the reader can continue at once.
func (q *packetQueue) submit(sess *Session, p protocol.Packet, h playHandler) bool {
	return q.add(queuedPacket{session: sess, packet: p, handle: h})
}

// awaitTurn returns once every packet that is queued now has been handled.
// Vanilla queues Finish Configuration with the gameplay packets, so a player
// joins after everything that others sent before it.
func (q *packetQueue) awaitTurn(sess *Session) {
	turn := make(chan struct{})
	if !q.add(queuedPacket{session: sess, turn: turn}) {
		return
	}
	select {
	case <-turn:
	case <-sess.done:
	}
}

func (q *packetQueue) add(r queuedPacket) bool {
	sess, size := r.session, len(r.packet.Data)
	q.mu.Lock()
	defer q.mu.Unlock()
	in := &sess.queuedInput
	for q.open && in.packets > 0 && (in.packets >= maxQueuedPackets || in.bytes+size > maxQueuedPacketBytes) {
		room := make(chan struct{})
		in.room = room
		q.mu.Unlock()
		select {
		case <-room:
		case <-sess.done:
		}
		q.mu.Lock()
		if sess.gone() {
			return true
		}
	}
	if !q.open {
		return false
	}
	in.packets++
	in.bytes += size
	r.epoch = sess.inputEpoch.Load()
	q.pending = append(q.pending, r)
	return true
}

// take moves the oldest packets into group and releases their charge. With
// closing set, an empty queue stops accepting packets and later ones run on
// their reader.
func (q *packetQueue) take(group *[packetGroupSize]queuedPacket, closing bool) []queuedPacket {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := copy(group[:], q.pending[q.head:])
	if n == 0 {
		q.open = q.open && !closing
		return nil
	}
	clear(q.pending[q.head : q.head+n])
	q.head += n
	if q.head == len(q.pending) {
		q.pending, q.head = q.pending[:0], 0
	} else if q.head >= len(q.pending)-q.head && q.head >= 8*packetGroupSize {
		left := copy(q.pending, q.pending[q.head:])
		clear(q.pending[left:])
		q.pending, q.head = q.pending[:left], 0
	}
	for i := range group[:n] {
		in := &group[i].session.queuedInput
		in.packets--
		in.bytes -= len(group[i].packet.Data)
		if in.room != nil {
			close(in.room)
			in.room = nil
		}
	}
	return group[:n]
}

// putBack returns packets that a drain could not reach to the front.
func (q *packetQueue) putBack(rest []queuedPacket) {
	if len(rest) == 0 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range rest {
		in := &rest[i].session.queuedInput
		in.packets++
		in.bytes += len(rest[i].packet.Data)
	}
	if q.head >= len(rest) {
		q.head -= len(rest)
		copy(q.pending[q.head:], rest)
	} else {
		q.pending = slices.Insert(q.pending[q.head:], 0, rest...)
		q.head = 0
	}
}

// drainPlayPacketsOwned handles queued packets, including those that arrive
// meanwhile, until none are left or the time is used up.
func (s *Server) drainPlayPacketsOwned(limit time.Duration) {
	var scratch [packetGroupSize]queuedPacket
	start := time.Now()
	s.moveRun.open = s.simulationLanes() > 1
	defer func() {
		s.completeMovementRunOwned()
		s.moveRun.open = false
	}()
	for {
		group := s.simulation.packets.take(&scratch, false)
		if group == nil {
			return
		}
		rest := s.handleQueuedPacketsOwned(group, start.Add(limit))
		s.simulation.packets.putBack(rest)
		clear(rest)
		if len(rest) != 0 || time.Since(start) >= limit {
			return
		}
	}
}

// packetDrainLimit leaves room for the work the last frame needed. A quarter of
// the period always goes to input, so a slow world cannot starve it.
func (s *Server) packetDrainLimit() time.Duration {
	period := time.Duration(float64(time.Second) / s.clock.tickRate())
	return max(period/4, period-s.simulation.packets.tickWork-period/20)
}

// handleQueuedPacketsOwned keeps the order of each connection's packets.
// Nothing fixes which of two connections is read first, so movement passes
// alternate with passes for everything else. That gives long movement runs. A
// movement pass takes one step from each connection. It returns the packets it
// did not reach before the deadline, if there is one.
func (s *Server) handleQueuedPacketsOwned(group []queuedPacket, deadline time.Time) []queuedPacket {
	s.prepareMovementGroup(group)
	q := &s.simulation.packets
	left := q.left[:len(group)]
	for i := range left {
		left[i] = int32(i)
	}
	handled := 0
	for movement := true; len(left) > 0; movement = !movement {
		if q.pass++; q.pass == 0 {
			q.pass++
		}
		keep := left[:0]
		for at, i := range left {
			r := &group[i]
			sess, id := r.session, r.packet.ID
			if r.turn != nil {
				// A turn follows every older packet, also those that
				// this pass left to a later one.
				if len(keep) == 0 {
					s.handleQueuedPacketOwned(r)
				} else {
					keep = append(keep, i)
				}
				continue
			}
			step := movement && id != IDPlayClientTickEndSB
			if sess.drainPass == q.pass || movementPacket(id) != movement || step && sess.stepPass == q.pass {
				sess.drainPass = q.pass
				keep = append(keep, i)
				continue
			}
			if step {
				sess.stepPass = q.pass
			}
			s.handleQueuedPacketOwned(r)
			if handled++; handled%packetTimeCheck == 0 && !deadline.IsZero() && time.Now().After(deadline) {
				keep = append(keep, left[at+1:]...)
				// Both parts keep each connection's order, and every
				// target is at or before its source.
				for to, from := range keep {
					group[to] = group[from]
				}
				return group[:len(keep)]
			}
		}
		left = keep
	}
	return nil
}

func (s *Server) handleQueuedPacketOwned(r *queuedPacket) {
	if r.turn != nil {
		close(r.turn)
		return
	}
	// Vanilla skips a packet whose connection closed or left the Play
	// stage after it was queued.
	if r.epoch != r.session.inputEpoch.Load() || r.session.gone() {
		return
	}
	var mover *Session
	if movementPacket(r.packet.ID) {
		mover = r.session
	}
	// Only movement may join or pass the steps before it.
	if mover == nil || r.session.moveStep != 0 && r.packet.ID != IDPlayClientTickEndSB {
		s.completeMovementRunOwned()
	}
	s.simulationStepPacketOwned(mover, r.session, r.packet, r.handle)
}

// openPacketQueue accepts packets until the returned function runs. The game
// loop calls it so that nothing waits without a frame.
func (s *Server) openPacketQueue() func() {
	q := &s.simulation.packets
	q.mu.Lock()
	q.open = true
	q.mu.Unlock()
	return func() {
		s.simulation.mu.Lock()
		defer s.simulation.mu.Unlock()
		var scratch [packetGroupSize]queuedPacket
		for {
			group := q.take(&scratch, true)
			if group == nil {
				return
			}
			if !s.ShuttingDown() {
				s.handleQueuedPacketsOwned(group, time.Time{})
				continue
			}
			for i := range group {
				if group[i].turn != nil {
					close(group[i].turn)
				}
			}
		}
	}
}

// movementPacket reports the protocol 776 packets that can reuse the previous
// movement's locator inputs without a fresh cohort check.
func movementPacket(id int32) bool {
	switch id {
	case IDPlayMovePosSB, IDPlayMovePosRotSB, IDPlayMoveRotSB, IDPlayMoveStatusSB, IDPlayClientTickEndSB:
		return true
	}
	return false
}

// handledBetweenTicks reports the protocol 776 packets that vanilla does not
// queue. It answers some on arrival and runs chat, commands, signs and books
// as server tasks between two ticks.
func handledBetweenTicks(id int32) bool {
	switch id {
	case IDPlayKeepAliveSB, IDPlayPongSB, IDPlayPingRequestSB, IDPlayCustomPayloadSB, IDPlayCookieResponseSB,
		IDPlayChatMessageSB, IDPlayChatCommandSB, IDPlayChatCommandSignedSB, IDPlayChatAckSB,
		IDPlayEditBookSB, IDPlayUpdateSignSB, IDPlayConfigurationAcknowledgedSB:
		return true
	}
	return false
}
