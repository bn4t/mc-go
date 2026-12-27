package server

import (
	"net"
	"sync"
	"testing"
)

func TestPendingJavaSockets(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.MaxPlayers = 1000
	for i := 0; i < s.MaxPlayers; i++ {
		if !s.acceptJavaSocket() {
			t.Fatalf("socket %d denied with capacity available", i)
		}
		q := &Session{acceptedSocket: true, ver: LatestVersion()}
		q.playerRecord.java = q
		if err := s.reservePlayerSlotOwned(&q.playerRecord); err != nil {
			t.Fatal(err)
		}
		if err := s.reservePlayerSlotOwned(&q.playerRecord); err != nil || s.pendingJava.Load() != 0 {
			t.Fatalf("duplicate reservation changed accounting at %d", i)
		}
	}
	if s.occupiedSlots.Load() != 1000 {
		t.Fatal("lost Play slots")
	}
	if !s.acceptJavaSocket() {
		t.Fatal("full Play roster must allow Status and Login")
	}
	q := &Session{acceptedSocket: true, ver: LatestVersion()}
	q.playerRecord.java = q
	if err := s.reservePlayerSlotOwned(&q.playerRecord); err != errPlayerCapacity || s.pendingJava.Load() != 1 {
		t.Fatalf("full admission returned %v, pending %d", err, s.pendingJava.Load())
	}
	s.MaxPlayers++
	if err := s.reservePlayerSlotOwned(&q.playerRecord); err != nil {
		t.Fatal(err)
	}

	// Model concurrent accepts from multiple frontends over a full server.
	var wg sync.WaitGroup
	for range 4 * maxPendingJava {
		wg.Go(func() { s.acceptJavaSocket() })
	}
	wg.Wait()
	if n := s.pendingJava.Load(); n != maxPendingJava || s.acceptJavaSocket() {
		t.Fatalf("accepted %d waiting sockets", n)
	}
	// Existing sessions can still reconfigure when all permits are taken.
	s.releasePlayerSlotOwned(&q.playerRecord)
	s.releasePlayerSlotOwned(&q.playerRecord)
	if n := s.pendingJava.Load(); n != maxPendingJava+1 || s.acceptJavaSocket() {
		t.Fatalf("pending after releasing Play %d", n)
	}
	if err := s.reservePlayerSlotOwned(&q.playerRecord); err != nil || s.pendingJava.Load() != maxPendingJava {
		t.Fatalf("return from Configuration changed accounting: %v", err)
	}
	s.pendingJava.Add(-1)
	if !s.acceptJavaSocket() || s.acceptJavaSocket() {
		t.Fatal("did not recycle exactly one permit")
	}
}

func TestPendingJavaCleanup(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	c, _, _, _ := configurationBeforePlay(t, s, 776, "OnHold")
	if n := s.pendingJava.Load(); n != 1 {
		t.Fatalf("initial Configuration pending=%d", n)
	}
	_ = c.Close()
	waitPlayerConnections(t, s)
	if n := s.pendingJava.Load(); n != 0 {
		t.Fatalf("closed Configuration pending=%d", n)
	}
	s.Stop()
	a, b := net.Pipe()
	defer b.Close()
	s.handleConn(a)
	if n := s.pendingJava.Load(); n != 0 {
		t.Fatalf("shutdown race leaked %d permits", n)
	}
}
