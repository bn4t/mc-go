package server

import (
	"bytes"
	"testing"
	"time"

	"mc-go/internal/protocol"
)

// Stop between earlier handlers while a reply is in the input buffer.
// The watchdog should leave it for the normal ordered packet path.
func TestKeepAliveBufferedArrival(t *testing.T) {
	s := New("unused")
	sess, client := outboundPipe(t, s, true)
	if err := client.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	probe := sess.queueKeepAlive(sess.ids().PlayKeepAliveCB)
	packet, err := protocol.NewReader(client).ReadPacket()
	if err != nil || probe == nil || packet.ID != IDPlayKeepAliveCB {
		t.Fatal("challenge", err)
	}
	var stream bytes.Buffer
	w := protocol.NewWriter(&stream)
	w.SetThreshold(256)
	for _, p := range []protocol.Packet{{ID: IDPlayMoveStatusSB, Data: []byte{1}}, {ID: IDPlayClientTickEndSB}, {ID: IDPlayKeepAliveSB, Data: packet.Data}} {
		if err := w.WritePacket(p.ID, p.Data); err != nil {
			t.Fatal(err)
		}
	}
	sess.pr = protocol.NewReader(&stream)
	sess.pr.SetServerboundThreshold(256)
	sess.pr.EnableReadAhead()
	if p, err := sess.pr.ReadPacket(); err != nil || p.ID != IDPlayMoveStatusSB {
		t.Fatal("status", err)
	}
	sess.noteBufferedKeepAlive()
	stop := make(chan struct{})
	defer close(stop)
	done := make(chan bool, 1)
	go func() { done <- sess.waitForKeepAlive(probe, StatePlay, 5*time.Millisecond, stop) }()
	select {
	case got := <-done:
		t.Fatalf("finished early: %t", got)
	case <-time.After(30 * time.Millisecond):
	}
	if sess.keepAlive.Load() != probe || sess.gone() || sess.rtt.Load() != 0 || !probe.buffered.Load() {
		t.Fatal("probe changed before dispatch")
	}
	if p, err := sess.pr.ReadPacket(); err != nil || p.ID != IDPlayClientTickEndSB {
		t.Fatal("intervening packet lost", err)
	}
	p, err := sess.pr.ReadPacket()
	if err != nil || p.ID != IDPlayKeepAliveSB {
		t.Fatal("reply lost", err)
	}
	s.routeKeepAlive(sess, p)
	select {
	case ok := <-done:
		if !ok || sess.gone() || sess.keepAlive.Load() != nil {
			t.Fatal("failed to retire")
		}
	case <-time.After(time.Second):
		t.Fatal("watchdog stalled")
	}
}

func TestKeepAliveBufferedChallenge(t *testing.T) {
	s := New("unused")
	sess, _ := outboundPipe(t, s, false)
	var reply protocol.Buffer
	reply.Long(13)
	var stream bytes.Buffer
	w := protocol.NewWriter(&stream)
	for _, p := range []protocol.Packet{{ID: IDPlayClientTickEndSB}, {ID: IDPlayKeepAliveSB, Data: reply.Bytes()}} {
		if err := w.WritePacket(p.ID, p.Data); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		id      int64
		writing bool
		phase   int32
		cut     int
		want    bool
	}{
		{13, true, StatePlay, 0, true}, {12, true, StatePlay, 0, false}, {13, true, StatePlay, 1, false},
		{13, false, StatePlay, 0, false}, {13, true, StateConfiguration, 0, false},
	} {
		pr := protocol.NewReader(bytes.NewReader(stream.Bytes()[:stream.Len()-tc.cut]))
		pr.EnableReadAhead()
		if _, err := pr.ReadPacket(); err != nil {
			t.Fatal(err)
		}
		sess.pr = pr
		sess.state.Store(tc.phase)
		probe := &keepAliveProbe{id: tc.id}
		probe.writing.Store(tc.writing)
		sess.keepAlive.Store(probe)
		sess.noteBufferedKeepAlive()
		if probe.buffered.Load() != tc.want {
			t.Fatal("deferred incorrect challenge", tc)
		}
	}
}
