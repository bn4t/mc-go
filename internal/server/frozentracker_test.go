package server

import "testing"

// The idle player poll and the world step share a single tracker pass.
// Verify the last scheduled step too. It clears the pending count.
func TestPacedStepTrackerCount(t *testing.T) {
	s := simulationTestServer(t)
	s.clock.setFrozen(true)
	entityViewer(t, s, 776, "StepWatcher")
	skull := s.entities.Spawn(&Entity{Type: mustEntityType("wither_skull"), Dim: dimOverworld, X: .5, Y: -40, Z: .5})
	s.frozenTrackerStep()
	if skull.SyncCount != 1 || skull.TicksLived != 0 {
		t.Fatal("idle frame should only track")
	}
	s.clock.mu.Lock()
	s.clock.pacedStep = true
	s.clock.stepRemain = 3
	s.clock.mu.Unlock()
	for i := int64(1); i <= 3; i++ {
		s.frozenTrackerStep()
		if !s.runPacedStepOwned() {
			t.Fatalf("missed step %d", i)
		}
		if skull.SyncCount != i+1 || int64(skull.TicksLived) != i {
			t.Fatalf("step %d tracker %d age %d", i, skull.SyncCount, skull.TicksLived)
		}
	}
	s.frozenTrackerStep()
	if s.runPacedStepOwned() || skull.SyncCount != 5 || skull.TicksLived != 3 {
		t.Fatal("did not resume frozen cadence")
	}
}
