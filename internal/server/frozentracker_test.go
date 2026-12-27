package server

import (
	"testing"

	"mc-go/internal/world"
)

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

// Pair running and paced frames with their world ticks, then exercise an
// independent tick with no preceding player frame.
func TestArrowFrameTrackerCount(t *testing.T) {
	for _, name := range []string{"arrow", "spectral_arrow", "trident", "firework_rocket"} {
		t.Run(name, func(t *testing.T) {
			s := simulationTestServer(t)
			entityViewer(t, s, 776, "ArrowWatcher")
			e := s.entities.Spawn(&Entity{Type: mustEntityType(name), Dim: dimOverworld, X: .5, Y: -32, Z: .5, MotionX: .3})
			if name == "firework_rocket" {
				e.Fuse = 100
				e.MotionX = .25
				e.ShotAtAngle = true
			}
			check := func(track, age int, pre bool) {
				t.Helper()
				if e.SyncCount != int64(track) || int(e.TicksLived) != age || e.projectileTracked != pre {
					t.Fatalf("tracker %d age %d pretracked %t, want %d %d %t", e.SyncCount, e.TicksLived, e.projectileTracked, track, age, pre)
				}
			}
			s.clock.setFrozen(true)
			s.playerTickForFrameOwned(0)
			check(1, 0, false)
			s.clock.mu.Lock()
			s.clock.pacedStep = true
			s.clock.stepRemain = 1
			s.clock.mu.Unlock()
			s.playerTickForFrameOwned(0)
			check(2, 0, true)
			if !s.runPacedStepOwned() {
				t.Fatal("missed step")
			}
			check(2, 1, false)
			s.playerTickForFrameOwned(0)
			check(3, 1, false)
			s.clock.setFrozen(false)
			s.playerTickForFrameOwned(1)
			check(4, 1, true)
			s.gameTickOwned()
			check(4, 2, false)
			s.gameTickOwned()
			check(5, 3, false)

			if name == "firework_rocket" {
				if e.RocketLife != 3 || e.X != 1.25 {
					t.Fatalf("age %d position %v", e.RocketLife, e.X)
				}
				return
			}
			// The tip is in air after its old block disappears. Falling
			// through the stuck and flying branches must still track once.
			e.arrowStuckBlock, e.arrowHasBlock = world.BlockStateOf("stone", nil)
			e.arrowStuck = name != "trident"
			e.tridentStuck = name == "trident"
			s.gameTickOwned()
			check(6, 4, false)
			if e.arrowStuck || e.tridentStuck {
				t.Fatal("did not release into air")
			}
		})
	}
}
