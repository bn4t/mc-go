package server

import (
	"net"
	"testing"
	"time"
)

func TestConfigurationKeepAliveWaitsForWriteReceipt(t *testing.T) {
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	s := &Server{KeepAliveEvery: time.Second, KeepAliveTimeout: 5 * time.Second}
	sess := &Session{conn: conn, server: s, ver: LatestVersion(), done: make(chan struct{})}
	sess.initOutbound()
	takeChallenge := func() sendPkt {
		t.Helper()
		select {
		case packet := <-sess.sendCh:
			return packet
		default:
			t.Fatal("no Configuration challenge in the FIFO")
			return sendPkt{}
		}
	}
	start := time.Now()
	keepAlive := newConfigurationKeepAlive(s, start)
	if err := keepAlive.prepareRead(sess, start.Add(s.KeepAliveEvery)); err != nil {
		t.Fatal(err)
	}
	first := takeChallenge()
	defer sess.retireOutbound(first)
	if first.id != IDConfigKeepAliveCB || first.writtenAt == nil {
		t.Fatalf("first packet = %#x, write receipt = %t", first.id, first.writtenAt != nil)
	}

	written := start.Add(time.Minute)
	if err := keepAlive.prepareRead(sess, written); err != nil {
		t.Fatalf("while the write is queued: %v", err)
	}
	if len(sess.sendCh) != 0 || !keepAlive.expiresAt.IsZero() {
		t.Fatal("a queued challenge started the timeout or issued another challenge")
	}
	first.writtenAt <- written
	if err := keepAlive.prepareRead(sess, written.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if want := written.Add(s.KeepAliveTimeout); !keepAlive.expiresAt.Equal(want) {
		t.Fatalf("expiration = %v, want %v", keepAlive.expiresAt, want)
	}
	if err := keepAlive.acceptEcho(sess, first.data); err != nil {
		t.Fatal(err)
	}

	if err := keepAlive.prepareRead(sess, written.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	second := takeChallenge()
	defer sess.retireOutbound(second)
	if err := keepAlive.acceptEcho(sess, second.data); err != nil {
		t.Fatalf("echo before writer receipt: %v", err)
	}
	second.writtenAt <- written.Add(2 * time.Second)
	if err := keepAlive.prepareRead(sess, written.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	third := takeChallenge()
	defer sess.retireOutbound(third)
	if !keepAlive.expiresAt.IsZero() {
		t.Fatal("an earlier challenge's write receipt armed the new timeout")
	}
	if err := keepAlive.finish(sess); err != nil {
		t.Fatal(err)
	}
	if err := keepAlive.prepareRead(sess, written.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(sess.sendCh) != 0 {
		t.Fatal("a challenge was queued after outbound Finish")
	}
	if err := keepAlive.acceptEcho(sess, third.data); err != nil {
		t.Fatalf("pending echo after outbound Finish: %v", err)
	}
}
