package server

import (
	"slices"
	"testing"
	"time"

	"mc-go/internal/protocol"
)

func queueTestSession() *Session {
	sess := &Session{ver: LatestVersion(), done: make(chan struct{})}
	sess.state.Store(StatePlay)
	return sess
}

// queuePacket queues a packet whatever its body holds.
func queuePacket(s *Server, sess *Session, p protocol.Packet, h playHandler) {
	if !s.simulation.packets.submit(sess, p, h) {
		s.simulationStepPacket(nil, sess, p, h)
	}
}

func drainQueued(s *Server) {
	s.simulation.mu.Lock()
	defer s.simulation.mu.Unlock()
	s.drainPlayPacketsOwned(time.Minute)
}

// Each connection's packets run in their order, with the hooks of one packet
// completed before the next. Movement of several connections may go together.
// Only the drain runs them.
func TestPacketQueueOrder(t *testing.T) {
	s := simulationTestServer(t)
	stop := s.openPacketQueue()
	defer stop()
	const count = 2*packetGroupSize + 5
	sessions := []*Session{queueTestSession(), queueTestSession(), queueTestSession()}
	ids := []int32{IDPlayMovePosRotSB, IDPlayClientTickEndSB, IDPlayUseItemOnSB, IDPlayClickContainerSB}
	var got []int
	want := make([][]int, len(sessions))
	for i := 1; i <= count; i++ {
		sess, id := sessions[i%len(sessions)], ids[i%len(ids)]
		queuePacket(s, sess, protocol.Packet{ID: id, Data: []byte{byte(i)}}, func(owner *Server, who *Session, p protocol.Packet) {
			if owner != s || who != sess || p.ID != id || len(p.Data) != 1 || p.Data[0] != byte(i) {
				t.Error("request identity changed")
			}
			if moving := s.wpMover == sess; moving != movementPacket(id) {
				t.Errorf("packet %#x movement scope %v", id, moving)
			}
			got = append(got, i)
			if !s.queueSimulationAction(func() {
				if s.wpMover != nil {
					t.Error("hook inside movement")
				}
				got = append(got, -i)
			}) {
				t.Error("hook rejected")
			}
		})
		want[i%len(sessions)] = append(want[i%len(sessions)], i, -i)
	}
	if len(got) != 0 {
		t.Fatal("packet ran before the frame")
	}
	drainQueued(s)
	each := make([][]int, len(sessions))
	for k := 0; k+1 < len(got); k += 2 {
		if got[k+1] != -got[k] {
			t.Fatalf("hook of %d ran after %d", got[k], got[k+1])
		}
		each[got[k]%len(sessions)] = append(each[got[k]%len(sessions)], got[k], got[k+1])
	}
	for i, sess := range sessions {
		if !slices.Equal(each[i], want[i]) {
			t.Fatalf("connection %d got %v want %v", i, each[i], want[i])
		}
		if sess.queuedInput != (queuedInput{}) {
			t.Fatal("retained charge", sess.queuedInput)
		}
	}
}

// A drain that runs out of time leaves the rest in order, again charged to its
// connection, and the next one continues there.
func TestPacketQueueCarriesRemainder(t *testing.T) {
	s := simulationTestServer(t)
	stop := s.openPacketQueue()
	defer stop()
	sess := queueTestSession()
	const count = 8*packetGroupSize + 7
	var got []int
	for i := range count {
		queuePacket(s, sess, protocol.Packet{ID: IDPlaySwingArmSB, Data: []byte{1}}, func(*Server, *Session, protocol.Packet) {
			got = append(got, i)
		})
		if i%200 == 199 {
			s.simulation.mu.Lock()
			s.drainPlayPacketsOwned(0)
			s.simulation.mu.Unlock()
			if want := i + 1 - len(got); len(got)%packetTimeCheck != 0 || sess.queuedInput != (queuedInput{packets: want, bytes: want}) {
				t.Fatalf("handled %d of %d, charge %+v", len(got), i+1, sess.queuedInput)
			}
		}
	}
	drainQueued(s)
	for i, n := range got {
		if n != i {
			t.Fatalf("packet %d ran at %d", n, i)
		}
	}
	if len(got) != count || sess.queuedInput != (queuedInput{}) {
		t.Fatalf("handled %d of %d, charge %+v", len(got), count, sess.queuedInput)
	}
}

// Packets that vanilla does not queue run on their reader, ahead of earlier
// gameplay packets from the same connection.
func TestPacketQueueBetweenTicks(t *testing.T) {
	s := simulationTestServer(t)
	stop := s.openPacketQueue()
	defer stop()
	sess := queueTestSession()
	var got []int32
	record := func(_ *Server, _ *Session, p protocol.Packet) { got = append(got, p.ID) }
	bodies := validPlayBodies()
	for _, id := range []int32{IDPlayMovePosSB, IDPlayPingRequestSB, IDPlaySwingArmSB, IDPlayChatCommandSB} {
		s.playPacketAction(sess, protocol.Packet{ID: id, Data: bodies[id]}, record)
	}
	drainQueued(s)
	if want := []int32{IDPlayPingRequestSB, IDPlayChatCommandSB, IDPlayMovePosSB, IDPlaySwingArmSB}; !slices.Equal(got, want) {
		t.Fatalf("got %#x want %#x", got, want)
	}
}

// Leftovers of several connections keep each connection's order when a drain
// stops inside a group and later packets are already waiting.
func TestPacketQueueStopsInsideGroup(t *testing.T) {
	s := simulationTestServer(t)
	stop := s.openPacketQueue()
	defer stop()
	sessions := make([]*Session, 7)
	for i := range sessions {
		sessions[i] = queueTestSession()
	}
	ids := []int32{IDPlayMovePosSB, IDPlayMovePosSB, IDPlayClientTickEndSB, IDPlaySwingArmSB, IDPlayMovePosSB}
	next := make([]int, len(sessions))
	total := 0
	for i := range 3 * packetGroupSize {
		who := i * 3 % len(sessions)
		n := i / len(sessions)
		queuePacket(s, sessions[who], protocol.Packet{ID: ids[(i*5+n)%len(ids)], Data: make([]byte, n%3)}, func(*Server, *Session, protocol.Packet) {
			if next[who] != n {
				t.Errorf("connection %d ran %d, want %d", who, n, next[who])
			}
			next[who]++
			total++
		})
		if i%50 == 49 {
			s.simulation.mu.Lock()
			s.drainPlayPacketsOwned(0)
			s.simulation.mu.Unlock()
		}
	}
	for sum := -1; sum != 0; {
		s.simulation.mu.Lock()
		s.drainPlayPacketsOwned(0)
		s.simulation.mu.Unlock()
		sum = 0
		for _, q := range sessions {
			sum += q.queuedInput.packets
		}
	}
	if total != 3*packetGroupSize {
		t.Fatalf("handled %d packets", total)
	}
	for i, q := range sessions {
		if q.queuedInput != (queuedInput{}) {
			t.Fatal("retained charge", i, q.queuedInput)
		}
	}
}

func TestPacketQueueDropsStalePackets(t *testing.T) {
	s := simulationTestServer(t)
	stop := s.openPacketQueue()
	defer stop()
	for name, change := range map[string]func(*Session){
		"stage":   func(q *Session) { q.state.Store(stateAwaitingReconfigurationAck) },
		"closing": func(q *Session) { q.closing.Store(true) },
		"closed":  func(q *Session) { close(q.done) },
		"rejoin":  func(q *Session) { q.inputEpoch.Add(1) },
	} {
		sess := queueTestSession()
		ran := 0
		for range 2 {
			queuePacket(s, sess, protocol.Packet{ID: IDPlayMoveStatusSB}, func(*Server, *Session, protocol.Packet) {
				ran++
				change(sess)
			})
		}
		drainQueued(s)
		if ran != 1 {
			t.Errorf("%s: %d packets ran, want 1", name, ran)
		}
	}
}

// One connection cannot grow the queue without limit. Its reader waits for the
// next frame while other connections continue.
func TestPacketQueueBackpressure(t *testing.T) {
	for _, tc := range []struct{ name, release string }{{"drain", "drain"}, {"disconnect", "close"}} {
		t.Run(tc.name, func(t *testing.T) {
			s := simulationTestServer(t)
			stop := s.openPacketQueue()
			defer stop()
			sess, other := queueTestSession(), queueTestSession()
			ran := 0
			count := func(*Server, *Session, protocol.Packet) { ran++ }
			for range maxQueuedPackets {
				queuePacket(s, sess, protocol.Packet{ID: IDPlaySwingArmSB}, count)
			}
			extra := make(chan struct{})
			go func() {
				defer close(extra)
				queuePacket(s, sess, protocol.Packet{ID: IDPlaySwingArmSB}, count)
			}()
			select {
			case <-extra:
				t.Fatal("reader passed the limit")
			case <-time.After(20 * time.Millisecond):
			}
			queuePacket(s, other, protocol.Packet{ID: IDPlaySwingArmSB}, count)
			want := maxQueuedPackets + 2
			if tc.release == "drain" {
				drainQueued(s)
			} else {
				close(sess.done)
				want = 1
			}
			select {
			case <-extra:
			case <-time.After(5 * time.Second):
				t.Fatal("reader stayed blocked")
			}
			drainQueued(s)
			if ran != want {
				t.Fatalf("%d packets ran, want %d", ran, want)
			}
		})
	}
}

// Concurrent readers keep their own order through open, frames and close.
func TestPacketQueueConcurrentReaders(t *testing.T) {
	s := simulationTestServer(t)
	const readers, frames = 32, 400
	last := make([]int, readers)
	done := make(chan struct{}, readers)
	stop := s.openPacketQueue()
	for i := range readers {
		sess := queueTestSession()
		go func() {
			for n := 1; n <= frames; n++ {
				queuePacket(s, sess, protocol.Packet{ID: IDPlayMoveStatusSB}, func(*Server, *Session, protocol.Packet) {
					if last[i] != n-1 {
						t.Errorf("reader %d ran %d after %d", i, n, last[i])
					}
					last[i] = n
				})
			}
			done <- struct{}{}
		}()
	}
	for range 20 {
		drainQueued(s)
	}
	stop()
	for range readers {
		<-done
	}
	s.simulation.mu.Lock()
	defer s.simulation.mu.Unlock()
	for i, n := range last {
		if n != frames {
			t.Errorf("reader %d finished at %d", i, n)
		}
	}
	if q := &s.simulation.packets; q.open || len(q.pending) != 0 || q.head != 0 {
		t.Error("queue still holds packets")
	}
}

// A joining player's turn comes after every packet that was queued before it,
// also when one group handles a connection's packets in several passes.
func TestPacketQueueTurnFollowsOlderPackets(t *testing.T) {
	s := simulationTestServer(t)
	stop := s.openPacketQueue()
	sess, joiner := queueTestSession(), queueTestSession()
	turn := make(chan struct{})
	taken := func() bool {
		select {
		case <-turn:
			return true
		default:
			return false
		}
	}
	older := 0
	for _, id := range []int32{IDPlayMoveStatusSB, IDPlayMoveStatusSB, IDPlayClientStatusSB, IDPlayMoveStatusSB, IDPlayClientStatusSB} {
		queuePacket(s, sess, protocol.Packet{ID: id}, func(*Server, *Session, protocol.Packet) {
			if taken() {
				t.Errorf("turn came before older packet %d", older)
			}
			older++
		})
	}
	if !s.simulation.packets.add(queuedPacket{session: joiner, turn: turn}) {
		t.Fatal("turn rejected")
	}
	if taken() {
		t.Fatal("turn before the frame")
	}
	drainQueued(s)
	if older != 5 || !taken() {
		t.Errorf("handled %d older packets, turn taken %v", older, taken())
	}

	// Shutdown releases a waiting reader, and a closed queue makes nobody
	// wait.
	s.shuttingDown.Store(true)
	released := make(chan struct{})
	go func() { s.simulation.packets.awaitTurn(joiner); close(released) }()
	for waiting := false; !waiting; time.Sleep(time.Millisecond) {
		s.simulation.packets.mu.Lock()
		waiting = joiner.queuedInput.packets == 1
		s.simulation.packets.mu.Unlock()
	}
	stop()
	<-released
	s.simulation.packets.awaitTurn(joiner)
}
