package world

import (
	"sync"
	"testing"
	"time"
)

func TestPointReadRepliesDuringConcurrentWrites(t *testing.T) {
	w := New(nil, 8)
	t.Cleanup(w.Stop)
	states := [...]Block{Stone, Grass, Dirt}
	var group sync.WaitGroup
	for worker := range 16 {
		group.Add(1)
		go func() {
			defer group.Done()
			pos := Pos{X: worker - 8, Y: 64, Z: worker + 23}
			for i := range 256 {
				want := states[(worker+i)%len(states)]
				w.SetBlock(pos, want)
				if got := w.GetBlock(pos); got != want {
					t.Errorf("worker %d point %v after write %d: got %d, want %d", worker, pos, i, got, want)
					return
				}
			}
		}()
	}
	group.Wait()
}

func TestPointReadReplyAcrossStop(t *testing.T) {
	pending := Pos{X: 1, Y: 1, Z: 1}
	override := Pos{X: 2, Y: 1, Z: 1}
	entered := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	w := NewGen(nil, 1, func(pos Pos) Block {
		if pos == pending {
			close(entered)
			<-release
			return Grass
		}
		return Dirt
	})
	t.Cleanup(func() {
		unblock()
		w.Stop()
	})
	w.SetBlock(override, Stone)
	reply := make(chan Block, 1)
	go func() { reply <- w.GetBlock(pending) }()

	deadline := time.After(10 * time.Second)
	await := func(signal <-chan struct{}, phase string) {
		t.Helper()
		select {
		case <-signal:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", phase)
		}
	}
	await(entered, "accepted point read")
	stopped := make(chan struct{})
	go func() {
		w.Stop()
		close(stopped)
	}()
	await(w.shards[0].stopCh, "shard stop request")
	unblock()
	select {
	case got := <-reply:
		if got != Grass {
			t.Errorf("accepted read during stop got %d, want grass", got)
		}
	case <-deadline:
		t.Fatal("accepted read never received its reply")
	}
	await(stopped, "world stop completion")
	if got := w.GetBlock(override); got != Stone {
		t.Errorf("stopped override read got %d, want stone", got)
	}
	if got := w.GetBlock(Pos{X: 3, Y: 1, Z: 1}); got != Dirt {
		t.Errorf("stopped generated read got %d, want dirt", got)
	}
}

func BenchmarkWorldPointRead(b *testing.B) {
	w := New(nil, 8)
	b.Cleanup(w.Stop)
	var points [256]Pos
	for i := range points {
		points[i] = Pos{X: i%16 - 8, Y: -61, Z: i/16 - 8}
		if i%2 == 0 {
			w.SetBlock(points[i], Stone)
		}
	}
	b.ReportAllocs()
	next := 0
	for b.Loop() {
		_ = w.GetBlock(points[next])
		next = (next + 1) % len(points)
	}
}
