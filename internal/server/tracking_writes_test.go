package server

import (
	"bytes"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"mc-go/internal/protocol"
)

func TestTrackingWriteFIFO(t *testing.T) {
	s := simulationTestServer(t)
	s.TrackingWriteInterval = time.Millisecond
	w := &s.trackingWrites
	q, _ := outboundPipe(t, s, false)
	ids := q.ids()
	packets := []int32{ids.PlayMoveEntityPos, ids.PlayRotateHead, ids.PlayWaypoint, ids.PlayMoveEntityPosRot, ids.PlayMoveEntityRot}
	var charge int64
	send := func(i int) {
		t.Helper()
		id := packets[i%len(packets)]
		if err := q.write(id, []byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
		charge += int64(protocol.VarIntLen(id) + 1)
	}
	send(0)
	if len(q.sendCh) != 1 || q.trackingListed {
		t.Fatal("scheduled without a live publisher")
	}
	w.active = true
	for i := 1; i <= 5; i++ {
		send(i)
	}
	if len(q.sendCh) != 1 || len(q.trackingPending) != 5 || len(w.pending) != 1 || q.outPackets != 6 || q.outBytes != charge {
		t.Fatal("admission", len(q.sendCh), len(q.trackingPending), len(w.pending), q.outPackets, q.outBytes, charge)
	}
	// A receipt must make progress before the next timer pulse.
	receipt := make(chan struct{})
	if err := q.writePacket(sendPkt{id: packets[1], data: []byte{6}, delivered: receipt}); err != nil {
		t.Fatal(err)
	}
	if len(q.sendCh) != 7 || len(q.trackingPending) != 0 {
		t.Fatal("held delivery receipt")
	}
	send(7)
	if len(w.pending) != 1 {
		t.Fatal("duplicate listing")
	}
	reuse := w.publish(nil, false)
	if q.trackingListed || len(q.sendCh) != 8 || len(reuse) != 0 || cap(reuse) < 1 || reuse[:1][0] != nil {
		t.Fatal("kept reference")
	}
	send(8)
	w.publish(nil, true)
	send(9)
	if w.active || q.trackingListed || len(q.sendCh) != 10 {
		t.Fatal("writer after shutdown")
	}
	for i := range 10 {
		p := <-q.sendCh
		if p.id != packets[i%len(packets)] || len(p.data) != 1 || int(p.data[0]) != i || (p.delivered == receipt) != (i == 6) {
			t.Fatalf("%d: %+v", i, p)
		}
		q.retireOutbound(p)
	}
	if q.outPackets != 0 || q.outBytes != 0 {
		t.Fatal("held charges")
	}
	for _, p := range q.trackingPending[:cap(q.trackingPending)] {
		if p.data != nil {
			t.Fatal("retained payload")
		}
	}
}

func TestTrackingWriteLimits(t *testing.T) {
	for _, abort := range []bool{false, true} {
		s := simulationTestServer(t)
		s.TrackingWriteInterval = time.Millisecond
		s.OutboundPacketLimit = 2*outboundPageSize + 7
		w := &s.trackingWrites
		w.active = true
		q, _ := outboundPipe(t, s, false)
		id := q.ids().PlayWaypoint
		for i := range s.OutboundPacketLimit {
			if err := q.write(id, []byte{byte(i), byte(i >> 8)}); err != nil {
				t.Fatal(i, err)
			}
		}
		if len(q.trackingPending) != 7 || q.outFirst == nil {
			t.Fatal("missing overflow page or tail")
		}
		want := s.OutboundPacketLimit
		if abort {
			if err := q.write(id, nil); !errors.Is(err, ErrOutboundLimit) {
				t.Fatal(err)
			}
			want -= 7
		}
		w.publish(nil, true)
		if q.outPackets != want || q.outBytes != int64(2+protocol.VarIntLen(id))*int64(want) || len(q.trackingPending) != 0 || q.trackingListed {
			t.Fatal("lost accounting", q.outPackets, want)
		}
		for i := range want {
			select {
			case p := <-q.sendCh:
				if len(p.data) != 2 || int(p.data[0])+int(p.data[1])<<8 != i {
					t.Fatal("order", i, p.data)
				}
				q.retireOutbound(p)
			default:
				t.Fatal("stalled", i)
			}
		}
		if q.outFirst != nil || q.outLast != nil || q.outPackets != 0 || q.outBytes != 0 {
			t.Fatal("retained after retirement")
		}
	}
}

func TestTrackingWriteGuards(t *testing.T) {
	s := simulationTestServer(t)
	q, _ := outboundPipe(t, s, false)
	w := &s.trackingWrites
	w.active = true
	id := q.ids().PlayWaypoint
	check := func() {
		t.Helper()
		if err := q.write(id, nil); err != nil {
			t.Fatal(err)
		}
		if len(q.sendCh) != 1 || q.trackingListed {
			t.Fatal("unexpected delay")
		}
		q.retireOutbound(<-q.sendCh)
	}
	check()
	s.TrackingWriteInterval = time.Millisecond
	q.outPacketLimit = outboundPageSize
	check()
	q.outPacketLimit = defaultOutboundPackets
	q.outByteLimit = 64 * 1024
	check()
	q.outByteLimit = defaultOutboundBytes
	q.state.Store(StateConfiguration)
	check()
	q.state.Store(StatePlay)
	if q.deferTracking(&sendPkt{id: id, playOnly: true}) || q.deferTracking(&sendPkt{id: id, data: make([]byte, 513)}) || q.deferTracking(&sendPkt{id: q.ids().PlayDisconnect}) {
		t.Fatal("unsafe delay")
	}
}

func TestTrackingWriteLive(t *testing.T) {
	s := simulationTestServer(t)
	s.TrackingWriteInterval = 2 * time.Millisecond
	stop := s.startTrackingWrites()
	defer stop()
	q, conn := outboundPipe(t, s, true)
	if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	q.setWriteThreshold(32)
	r := protocol.NewReader(conn)
	r.SetThreshold(32)
	id := q.ids().PlayMoveEntityPos
	for _, size := range []int{3, 43, 12, 256} {
		data := bytes.Repeat([]byte{byte(size)}, size)
		if err := q.write(id, data); err != nil {
			t.Fatal(err)
		}
		p, err := r.ReadPacket()
		if err != nil || p.ID != id || !bytes.Equal(p.Data, data) {
			t.Fatalf("wire length %d got %#v %v", size, p, err)
		}
	}
	for i := range 127 {
		if err := q.write(id, []byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
	}
	q.closeQueue()
	q.wg.Wait()
	if n, b := outboundPending(q); n != 0 || b != 0 {
		t.Fatalf("pending %d/%d", n, b)
	}
}

func TestTrackingWriteConcurrentStop(t *testing.T) {
	s := simulationTestServer(t)
	s.TrackingWriteInterval = 10 * time.Microsecond
	stop := s.startTrackingWrites()
	var players []*Session
	for range 12 {
		q, _ := outboundPipe(t, s, false)
		players = append(players, q)
	}
	var group sync.WaitGroup
	start := make(chan struct{})
	for _, q := range players {
		group.Go(func() {
			if err := q.write(q.ids().PlayRotateHead, []byte{0}); err != nil {
				t.Error(err)
				return
			}
			<-start
			for i := 1; i < 600; i++ {
				if err := q.write(q.ids().PlayRotateHead, []byte{byte(i)}); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	close(start)
	stop()
	group.Wait()
	if len(s.trackingWrites.pending) != 0 {
		t.Fatal("sessions retained")
	}
	for _, q := range players {
		if q.trackingListed || len(q.trackingPending) != 0 || q.outPackets != 600 {
			t.Fatal("missed shutdown")
		}
		for i := range 600 {
			select {
			case p := <-q.sendCh:
				if len(p.data) != 1 || p.data[0] != byte(i) {
					t.Fatal("out of order", i)
				}
				q.retireOutbound(p)
			default:
				t.Fatal("short queue", i)
			}
		}
	}
}

type trackingWriteSide struct {
	net.Conn
	sent bool
}

func (c *trackingWriteSide) CloseWrite() error { c.sent = true; return nil }

// Exercise the successful TCP half-close path. The reader is still
// alive, so abandoning work cannot depend on the reader closing done.
func TestTrackingWriteTerminal(t *testing.T) {
	s := simulationTestServer(t)
	s.TrackingWriteInterval = time.Millisecond
	s.trackingWrites.active = true
	q, c := outboundPipe(t, s, false)
	side := &trackingWriteSide{Conn: q.conn}
	q.conn = side
	if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := q.write(q.ids().PlayDisconnect, literal("test").content()); err != nil {
		t.Fatal(err)
	}
	if err := q.write(q.ids().PlayWaypoint, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if len(q.trackingPending) != 1 {
		t.Fatal("missing late write")
	}
	q.wg.Add(1)
	go q.writeLoop()
	p, err := protocol.NewReader(c).ReadPacket()
	if err != nil || p.ID != q.ids().PlayDisconnect {
		t.Fatalf("terminal %#x: %v", p.ID, err)
	}
	q.wg.Wait()
	if !side.sent || !q.outTerminal || q.outPackets != 0 || q.outBytes != 0 || len(q.trackingPending) != 0 {
		t.Fatal("held after half close", side.sent, q.outTerminal, q.outPackets, q.outBytes)
	}
	s.trackingWrites.publish(nil, true)
	if len(q.sendCh) != 0 || q.trackingListed {
		t.Fatal("late publication after writer returned")
	}
	if err := q.write(q.ids().PlayWaypoint, nil); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("reopened: %v", err)
	}
}

func TestTrackingWriteFlush(t *testing.T) {
	s := simulationTestServer(t)
	s.TrackingWriteInterval = time.Millisecond
	s.trackingWrites.active = true
	q, c := outboundPipe(t, s, true)
	if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	id := q.ids().PlayMoveEntityPosRot
	if err := q.write(id, []byte{8}); err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	go func() { q.flush(2 * time.Second); close(finished) }()
	p, err := protocol.NewReader(c).ReadPacket()
	if err != nil || p.ID != id || !bytes.Equal(p.Data, []byte{8}) {
		t.Fatal("explicit flush stalled", err)
	}
	<-finished
	s.trackingWrites.publish(nil, true)
	if n, b := outboundPending(q); n != 0 || b != 0 {
		t.Fatal("double publication", n, b)
	}
}
