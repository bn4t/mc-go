package server

import (
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"mc-go/internal/protocol"
)

// Hold a world step while more than two groups of readers become
// ready. Compare against actual queue order, not goroutine launch order.
func TestMovementGroupOrder(t *testing.T) {
	s := simulationTestServer(t)
	const count = 2*movementGroupSize + 5
	s.online.Store(count)
	queue := &s.simulation.movement
	var readers sync.WaitGroup
	var got, want []int
	s.simulation.mu.Lock()
	for i := 1; i <= count; i++ {
		sess := &Session{ver: LatestVersion()}
		sess.state.Store(StatePlay)
		readers.Go(func() {
			s.playPacketAction(sess, protocol.Packet{ID: IDPlayMoveStatusSB, Data: []byte{byte(i)}}, func(owner *Server, who *Session, p protocol.Packet) {
				if owner != s || who != sess || s.wpMover != sess || len(p.Data) != 1 || p.Data[0] != byte(i) {
					t.Error("request identity changed")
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
		})
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		queue.mu.Lock()
		want = want[:0]
		for r := queue.head; r != nil; r = r.next {
			i := int(r.packet.Data[0])
			want = append(want, i, -i)
		}
		queue.mu.Unlock()
		if len(want) == 2*count || time.Now().After(deadline) {
			break
		}
		runtime.Gosched()
	}
	s.simulation.mu.Unlock()
	readers.Wait()
	if len(want) != count*2 || !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if queue.head != nil || queue.tail != nil {
		t.Fatal("retained requests")
	}
}

func TestMovementGroupHandoff(t *testing.T) {
	s := simulationTestServer(t)
	const count = 48
	s.online.Store(count)
	var wg sync.WaitGroup
	arrived, release := make(chan struct{}), make(chan struct{})
	s1, s2 := &Session{ver: LatestVersion()}, &Session{ver: LatestVersion()}
	s1.state.Store(StatePlay)
	s2.state.Store(StatePlay)
	wg.Go(func() {
		s.playPacketAction(s1, protocol.Packet{ID: IDPlayMoveRotSB}, func(*Server, *Session, protocol.Packet) {
			close(arrived)
			<-release
			s2.state.Store(stateDisconnecting)
		})
	})
	select {
	case <-arrived:
	case <-time.After(3 * time.Second):
		t.Fatal("no leader")
	}
	wg.Go(func() {
		s.playPacketAction(s2, protocol.Packet{ID: IDPlayMovePosSB}, func(*Server, *Session, protocol.Packet) {
			t.Error("retired session received movement")
		})
	})
	m := &s.simulation.movement
	deadline := time.Now().Add(3 * time.Second)
	for {
		m.mu.Lock()
		ready := m.tail != nil && m.tail.session == s2
		m.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			close(release)
			wg.Wait()
			t.Fatal("request could not join an active group")
		}
		runtime.Gosched()
	}
	close(release)
	wg.Wait()
	if m.head != nil || m.tail != nil {
		t.Fatal("retained retired session")
	}
}

func TestMovementGroupConcurrentReaders(t *testing.T) {
	s := simulationTestServer(t)
	const count = 64
	s.online.Store(count)
	var wg sync.WaitGroup
	var committed int
	for range count {
		sess := &Session{ver: LatestVersion()}
		sess.state.Store(StatePlay)
		wg.Go(func() {
			for frame := range 20 {
				for _, id := range []int32{IDPlayMovePosRotSB, IDPlayClientTickEndSB, IDPlayUseItemOnSB} {
					called := false
					s.playPacketAction(sess, protocol.Packet{ID: id}, func(owner *Server, q *Session, p protocol.Packet) {
						if called || p.ID != id || q != sess || owner != s {
							t.Errorf("frame %d wrong callback", frame)
						}
						if id == IDPlayUseItemOnSB {
							if s.wpMover != nil {
								t.Error("ordinary packet entered movement group")
							}
						} else if s.wpMover != q {
							t.Error("lost movement scope")
						}
						called = true
						committed++
					})
					if !called {
						t.Errorf("frame %d returned before commit", frame)
						return
					}
				}
			}
		})
	}
	wg.Go(func() {
		for range 60 {
			s.simulationAction(func() { committed++ })
		}
	})
	wg.Wait()
	if committed != count*20*3+60 {
		t.Fatalf("committed %d", committed)
	}
}
