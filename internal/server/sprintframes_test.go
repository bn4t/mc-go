package server

import (
	"testing"
	"time"
)

func TestSprintOwnsPlayerFrames(t *testing.T) {
	for _, tc := range []struct {
		name   string
		frozen bool
	}{{"frozen", true}, {"running", false}} {
		t.Run(tc.name, func(t *testing.T) {
			s := simulationTestServer(t)
			p := entityViewer(t, s, 776, "SprintActive")
			p.active.Store(true)
			guest := entityViewer(t, s, 776, "SprintPending")
			guest.active.Store(false)
			s.clock.setFrozen(tc.frozen)
			stat := func(p *Session) int32 {
				p.statMu.Lock()
				defer p.statMu.Unlock()
				return p.ensureStats().counts[statKey{statCustom, CustomStatIDs["play_time"]}]
			}
			start, play, hidden := s.TickCount(), stat(p), stat(guest)
			p.attackTicker = 0
			guest.attackTicker = 0
			p.terrainGraceFrames = 0
			var count int32
			for _, n := range []int64{1, 2, 10, 35} {
				s.SprintTicks(n)
				count += int32(n + 1)
				if got := s.TickCount() - start; got != int64(count) {
					t.Fatalf("sprint %d age delta %d, want %d", n, got, count)
				}
				if got := stat(p) - play; got != count || int32(p.attackTicker) != count || int32(p.terrainGraceFrames) != min(count, int32(loadedGraceFrames)) {
					t.Fatalf("sprint %d play_time %d attack %d grace %d, frame %d", n, got, p.attackTicker, p.terrainGraceFrames, count)
				}
				if stat(guest) != hidden || guest.attackTicker != 0 {
					t.Fatal("unadmitted session advanced")
				}
				if s.clock.isFrozen() != tc.frozen || s.clock.sprintOwnsFrames() {
					t.Fatal("clock was not restored")
				}
			}
		})
	}
}

func TestSprintPausesWallDriver(t *testing.T) {
	grid := time.Now().Add(-time.Second)
	for _, active := range []bool{true, false} {
		// The second case represents stop after the final tick, before
		// report and restoration. It still reserves the runner.
		c := tickClock{sprinting: active, sprintRunning: true}
		wait, run, next := c.next(grid)
		if !c.sprintOwnsFrames() || wait <= 0 || run || !next.Equal(grid) {
			t.Fatalf("active %t wait %v run %t grid moved %v", active, wait, run, next.Sub(grid))
		}
	}
}
