package server

import (
	"testing"
	"time"
)

// Sample both sides from the simulation owner. A player tick that slipped
// between checking the freeze flag and acquiring ownership would add a
// living frame without advancing the world.
func TestResumedPlayerFrames(t *testing.T) {
	s := simulationTestServer(t)
	p := survivalSession(t, s, "ResumeFrames")
	s.SetFrozen(true)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() { s.runGameLoop(stop); close(done) }()
	t.Cleanup(func() { close(stop); <-done })

	type counts struct {
		age          int64
		player, base int
	}
	read := func() counts { return counts{s.gameTime(), int(p.locTicks), int(p.entityTicks)} }
	switchAfter := func(want int, freeze bool) counts {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			var got counts
			s.simulationAction(func() {
				got = read()
				if got.player >= want {
					s.SetFrozen(freeze)
				}
			})
			if got.player >= want {
				return got
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("timed out waiting for player tick %d", want)
		return counts{}
	}
	var last counts
	for _, pause := range []int{4, 7, 2} {
		start := switchAfter(last.player+pause, false)
		if start.age != last.age || start.base != start.player {
			t.Fatalf("frozen frames %+v -> %+v", last, start)
		}
		last = switchAfter(start.player+6, true)
		if last.age-start.age != int64(last.player-start.player) || last.base != last.player {
			t.Fatalf("running frames %+v -> %+v", start, last)
		}
	}
}
