package server

import (
	"bytes"
	"sync"
	"testing"

	"mc-go/internal/protocol"
)

func movementReader(t *testing.T, s *Server, threshold int32, following ...protocol.Packet) *Session {
	t.Helper()
	var wire bytes.Buffer
	w := protocol.NewWriter(&wire)
	w.SetThreshold(threshold)
	if err := w.WritePacket(IDPlayMoveStatusSB, []byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteBatch(following); err != nil {
		t.Fatal(err)
	}
	q := &Session{ver: LatestVersion(), server: s, pr: protocol.NewReader(&wire)}
	q.profile, _ = s.javaProfileFor(ProtocolVersion)
	q.state.Store(StatePlay)
	q.pr.SetServerboundThreshold(threshold)
	q.pr.EnableReadAhead()
	if p, err := q.pr.ReadPacket(); err != nil || p.ID != IDPlayMoveStatusSB {
		t.Fatal(p, err)
	}
	return q
}

func TestBufferedMovementBoundary(t *testing.T) {
	s := simulationTestServer(t)
	tick := protocol.Packet{ID: IDPlayClientTickEndSB}
	delta := [3]float64{.5, 0, .125}
	for _, threshold := range []int32{-1, 256} {
		q := movementReader(t, s, threshold, tick, tick)
		s.simulation.mu.Lock()
		q.setKnownMovement(delta)
		first := s.finishBufferedMovement(q)
		kept := q.lastDelta == delta && !q.receivedMovementThisTick
		second := s.finishBufferedMovement(q)
		cleared := q.lastDelta == [3]float64{}
		third := s.finishBufferedMovement(q)
		s.simulation.mu.Unlock()
		if !first || !second || !kept || !cleared || third {
			t.Fatalf("threshold %d read=%v/%v/%v kept=%v cleared=%v", threshold, first, second, third, kept, cleared)
		}
	}
	for _, first := range []protocol.Packet{{ID: IDPlayMoveStatusSB, Data: []byte{0}}, {ID: IDPlayClientTickEndSB, Data: []byte{1}}, {ID: IDPlayKeepAliveSB, Data: make([]byte, 8)}} {
		q := movementReader(t, s, 256, first, tick)
		if s.finishBufferedMovement(q) {
			t.Fatal("consumed intervening input", first)
		}
		if got, err := q.pr.ReadPacket(); err != nil || got.ID != first.ID || !bytes.Equal(got.Data, first.Data) {
			t.Fatal(got, err)
		}
	}
}

func TestBufferedMovementTransitions(t *testing.T) {
	s := simulationTestServer(t)
	s.online.Store(64)
	tick := protocol.Packet{ID: IDPlayClientTickEndSB}
	for _, switchState := range []func(*Session){
		func(q *Session) { q.state.Store(stateAwaitingReconfigurationAck) },
		func(q *Session) { q.closing.Store(true) },
		func(q *Session) { q.profile = &javaProfile{admitted: true} },
		func(q *Session) { q.profile = nil },
	} {
		q := movementReader(t, s, 256, tick)
		called := false
		s.playPacketAction(q, protocol.Packet{ID: IDPlayMoveStatusSB}, func(s *Server, q *Session, _ protocol.Packet) {
			q.setKnownMovement([3]float64{1, 0, 0})
			if !s.queueSimulationAction(func() {
				called = q.receivedMovementThisTick
				switchState(q)
			}) {
				t.Error("deferred change rejected")
			}
		})
		if !called || !q.receivedMovementThisTick {
			t.Fatal("tick end ran before the deferred change")
		}
		if p, err := q.pr.ReadPacket(); err != nil || p.ID != tick.ID {
			t.Fatal("lost frame", p, err)
		}
	}
}

func TestBufferedMovementReaders(t *testing.T) {
	s := simulationTestServer(t)
	const n = 96
	s.online.Store(n)
	tick := protocol.Packet{ID: IDPlayClientTickEndSB}
	var wg sync.WaitGroup
	for i := range n {
		q := movementReader(t, s, 256, tick, tick)
		wg.Go(func() {
			delta := [3]float64{float64(i) + 1, 0, 0}
			s.playPacketAction(q, protocol.Packet{ID: IDPlayMoveStatusSB}, func(s *Server, q *Session, _ protocol.Packet) {
				q.setKnownMovement(delta)
				if !s.queueSimulationAction(func() {
					if !q.receivedMovementThisTick {
						t.Error("tick end ran before move commit")
					}
				}) {
					t.Error("deferred assertion rejected")
				}
			})
			end := func() bool {
				p, err := q.pr.ReadPacket()
				if err != nil || p.ID != tick.ID {
					t.Error("lost tick boundary", i, p, err)
					return false
				}
				s.playPacketAction(q, p, (*Server).handleClientTickEnd)
				return true
			}
			// A time or group cutoff leaves the first boundary on the reader.
			if q.receivedMovementThisTick && !end() {
				return
			}
			if q.lastDelta != delta || q.receivedMovementThisTick {
				t.Error("first tick lost movement", i)
			}
			if end() && (q.lastDelta != [3]float64{} || q.receivedMovementThisTick) {
				t.Error("next tick kept movement", i)
			}
		})
	}
	wg.Wait()
}
