package server

import (
	"testing"
	"time"
)

func heldPacket(t *testing.T, q *Session, id int32, n byte) {
	t.Helper()
	if err := q.write(id, []byte{n}); err != nil {
		t.Fatal(err)
	}
}

func drainHeld(t *testing.T, q *Session, want ...byte) {
	t.Helper()
	for i, n := range want {
		select {
		case p := <-q.sendCh:
			if len(p.data) == 0 || p.data[0] != n {
				t.Fatalf("packet %d=%v, want %d", i, p.data, n)
			}
			q.retireOutbound(p)
		default:
			t.Fatalf("missing packet %d of %d", i, len(want))
		}
	}
	if len(q.sendCh) != 0 {
		t.Fatalf("%d unexpected packets", len(q.sendCh))
	}
}

func TestOutboundHoldPublishesAtFrameEnd(t *testing.T) {
	s := simulationTestServer(t)
	q, _ := outboundPipe(t, s, false)
	ids := q.ids()
	s.simulationAction(func() {
		s.holdOutboundOwned()
		s.holdOutboundOwned() // a world tick inside its paced frame
		heldPacket(t, q, ids.PlayBlockUpdateCB, 1)
		heldPacket(t, q, ids.PlayWaypoint, 2)
		s.releaseOutboundOwned()
		if len(q.sendCh) != 0 || len(q.trackingPending) != 2 || len(s.outboundHold.listed) != 1 || q.outPackets != 2 || q.outBytes == 0 {
			t.Fatal("nested tick published or missed a charge", len(q.sendCh), len(q.trackingPending), len(s.outboundHold.listed), q.outPackets)
		}
		s.releaseOutboundOwned()
	})
	drainHeld(t, q, 1, 2)
	if q.holdListed || q.outPackets != 0 || q.outBytes != 0 {
		t.Fatal("frame retained a listing or charge")
	}
	// Outside a frame, and without a game loop, nothing may wait.
	heldPacket(t, q, ids.PlayWaypoint, 3)
	heldPacket(t, q, ids.PlayBlockUpdateCB, 4)
	drainHeld(t, q, 3, 4)
}

func TestOutboundHoldKeepsFIFOAcrossReceiptsAndLargePackets(t *testing.T) {
	s := simulationTestServer(t)
	q, _ := outboundPipe(t, s, false)
	id := q.ids().PlayBlockUpdateCB
	s.simulationAction(func() {
		s.holdOutboundOwned()
		defer s.releaseOutboundOwned()
		heldPacket(t, q, id, 1)
		if err := q.writePacket(sendPkt{id: id, data: []byte{2}, delivered: make(chan struct{})}); err != nil {
			t.Fatal(err)
		}
		if len(q.sendCh) != 2 || len(q.trackingPending) != 0 {
			t.Fatal("a delivery receipt waited for the frame")
		}
		heldPacket(t, q, id, 3)
		large := make([]byte, 600)
		large[0] = 4
		if err := q.write(id, large); err != nil {
			t.Fatal(err)
		}
		if len(q.sendCh) != 4 {
			t.Fatal("a large packet overtook or joined the tail")
		}
		heldPacket(t, q, id, 5)
	})
	drainHeld(t, q, 1, 2, 3, 4, 5)
}

func TestOutboundHoldDefersOnlyLocatorBetweenFrames(t *testing.T) {
	s := simulationTestServer(t)
	q, _ := outboundPipe(t, s, false)
	gone, _ := outboundPipe(t, s, false)
	ids := q.ids()
	stop := s.paceHeldOutbound()
	heldPacket(t, q, ids.PlayWaypoint, 1)
	heldPacket(t, q, ids.PlayWaypoint, 2)
	heldPacket(t, gone, ids.PlayWaypoint, 1)
	if len(q.sendCh) != 0 || len(q.trackingPending) != 2 {
		t.Fatal("locator updates did not wait for the frame")
	}
	// Any other packet keeps its position behind them and leaves at once.
	heldPacket(t, q, ids.PlayBlockUpdateCB, 3)
	drainHeld(t, q, 1, 2, 3)
	heldPacket(t, q, ids.PlayWaypoint, 4)
	gone.closeQueue()
	s.simulationAction(func() { s.holdOutboundOwned(); s.releaseOutboundOwned() })
	drainHeld(t, q, 4)
	if gone.outPackets != 0 || gone.outBytes != 0 || gone.holdListed {
		t.Fatal("disconnected client kept its tail")
	}
	heldPacket(t, q, ids.PlayWaypoint, 5)
	stop()
	drainHeld(t, q, 5)
	heldPacket(t, q, ids.PlayWaypoint, 6)
	drainHeld(t, q, 6)
}

// Unbuffered turns make finish progress only in its own wakeup order.
func TestMovementQueueWakesNextLeaderLast(t *testing.T) {
	q := &movementQueue{}
	turns := make([]*movementRequest, movementGroupSize+1)
	for i := range turns {
		turns[i] = &movementRequest{turn: make(chan bool)}
		if i > 0 {
			turns[i-1].next = turns[i]
		}
	}
	leader := turns[movementGroupSize]
	q.head, q.tail = turns[0], leader
	done := make(chan struct{})
	go func() { q.finish(turns[:movementGroupSize]); close(done) }()
	for i, r := range turns[1:] {
		select {
		case lead := <-r.turn:
			if lead != (r == leader) {
				t.Fatalf("reader %d lead=%v", i+1, lead)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("reader %d waited behind a later wakeup", i+1)
		}
	}
	<-done
	if q.head != leader || q.tail != leader {
		t.Fatal("queue lost its next leader")
	}
}
