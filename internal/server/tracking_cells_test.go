package server

import (
	"math/rand/v2"
	"sync"
	"testing"
)

func TestTrackingCellChurn(t *testing.T) {
	var d sessionDirectory
	const n = 320
	peers := make([]*Session, n)
	check := func(want int) {
		t.Helper()
		seen := map[*Session]bool{}
		for cell, list := range d.cells {
			if len(list) == 0 {
				t.Fatal("empty bucket", cell)
			}
			for i, p := range list {
				q := p.player
				x, _, z, _, _, _ := q.Pos()
				if seen[q] || q.trackingSlot != i || q.trackingCell != cell || p.x != x || p.z != z || trackingCell(x, z) != cell {
					t.Fatalf("bad entry at %v slot %d", cell, i)
				}
				seen[q] = true
			}
			for _, p := range list[len(list):cap(list)] {
				if p.player != nil {
					t.Fatal("departed player retained")
				}
			}
		}
		if len(seen) != want {
			t.Fatalf("got %d connections, want %d", len(seen), want)
		}
	}
	for i := range peers {
		q := &Session{}
		q.setPos(.5, 64, .5, 0, 0, true)
		d.Store(i, q)
		peers[i] = q
	}
	check(n)
	r := rand.New(rand.NewPCG(26, 776))
	for _, i := range r.Perm(n)[:n-8] {
		peers[i].setPos(-.25-float64(i%8)*64, 70, 63.75, 0, 0, true)
		peers[i].setPos(-.75-float64(i%8)*64, 70, 63.25, 0, 0, true)
	}
	check(n)
	if points := d.cells[[2]int{}]; len(points) != 8 || cap(points) > 256 {
		t.Fatal("crowd storage retained", len(points), cap(points))
	}
	for i, index := range r.Perm(n) {
		d.Delete(index)
		if i%7 == 0 {
			check(n - i - 1)
		}
	}
	check(0)
}

func TestDeliveredTileChurn(t *testing.T) {
	q := &Session{sent: map[[2]int]bool{}}
	live := map[[2]int]bool{}
	r := rand.New(rand.NewPCG(776, 26))
	q.sentMu.Lock()
	defer q.sentMu.Unlock()
	for i := range 4096 {
		k := [2]int{r.IntN(33) - 16, r.IntN(33) - 16}
		on := i%3 != 0
		q.setDeliveredLocked(k, on)
		live[k] = on
		if i%8 == 0 {
			for k, want := range live {
				if q.deliveredLocked(k) != want || q.sent[k] != want {
					t.Fatalf("turn %d column %v want %v", i, k, want)
				}
			}
		}
	}
}

func TestDeliveredWindowTurnover(t *testing.T) {
	s := simulationTestServer(t)
	q := entityViewer(t, s, 776, "ColumnTurn")
	s.simulationAction(func() {
		q.resetChunks()
		live, other := [2]int{-1, -8}, [2]int{15, -8}
		q.sentMu.Lock()
		q.sent = make(map[[2]int]bool)
		q.queued = map[[2]int]bool{live: true, other: true}
		q.setDeliveredLocked(live, true)
		q.sentMu.Unlock()
		seen := func(k [2]int) bool { return q.columnSeenFrom(k[0], k[1], 2, k[0], k[1]) }
		if !seen(live) || seen(other) {
			t.Fatal("queued column mistaken for delivery")
		}
		q.sentMu.Lock()
		q.setDeliveredLocked(other, true)
		q.sentMu.Unlock()
		if !seen(live) || !seen(other) || q.columnSeenFrom(live[0], live[1], 2, other[0], other[1]) {
			t.Fatal("alias lost a live delivery or bypassed radius")
		}
		if err := s.finishWindowOwned(q, live[0], live[1], 2, nil); err != nil {
			t.Fatal(err)
		}
		if !seen(live) || seen(other) {
			t.Fatal("forgotten delivery remained visible")
		}
		q.sentMu.Lock()
		q.setDeliveredLocked(live, true)
		q.sentMu.Unlock()
		q.resetChunks()
		if seen(live) || seen(other) {
			t.Fatal("old dimension survived reset")
		}
	})
}

func TestDeliveredConcurrent(t *testing.T) {
	q := &Session{sent: map[[2]int]bool{}}
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			k := [2]int{i*16 - 32, -1}
			for range 128 {
				q.sentMu.Lock()
				q.setDeliveredLocked(k, true)
				q.sentMu.Unlock()
				if !q.columnSeenFrom(k[0], k[1], 2, k[0], k[1]) {
					t.Error("lost concurrent delivery")
					return
				}
				q.sentMu.Lock()
				q.setDeliveredLocked(k, false)
				q.sentMu.Unlock()
				if q.columnSeenFrom(k[0], k[1], 2, k[0], k[1]) {
					t.Error("forgotten column visible")
					return
				}
			}
		})
	}
	wg.Wait()
}
