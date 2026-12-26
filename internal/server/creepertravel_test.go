package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestCreeperNavigation(t *testing.T) {
	s := nativeSaveTestServer(t)
	w := s.dims[dimOverworld].w
	for x := 0; x <= 10; x++ {
		for z := 6; z <= 10; z++ {
			w.SetBlock(world.Pos{X: x, Y: 1, Z: z}, world.Stone)
		}
	}
	player, _ := enforceSession(t, s, "Aim")
	player.setMode(GameModeSurvival)
	player.entityID.Store(105)
	player.spawned.Store(true)
	player.setPos(2.5, 2, 8.5, 0, 0, true)
	e := &Entity{ID: 4, Type: mustEntityType("creeper"), Dim: dimOverworld, Living: true, Health: 20, X: 8.5, Y: 2, Z: 8.5, Yaw: 90, MotionY: -.0784, Grounded: true, SwellDir: -1, TickCount: 22}
	target := world.Pos{X: 2, Y: 2, Z: 8}
	e.creeper = &creeperPursuit{target: 105, goal: target, path: s.groundRoute(e, w, target)}
	e.Aggressive = true
	for frame := 1; frame <= 32; frame++ {
		e.TickCount++
		if !s.mobSwellStep(e) {
			t.Fatalf("lost target on frame %d", frame)
		}
		if (e.SwellDir > 0) != (frame >= 24) || e.Aggressive != (frame < 24) {
			t.Fatalf("tick %d chase=%v swell=%d", frame, e.Aggressive, e.SwellDir)
		}
		switch frame {
		case 1:
			if e.X != 8.4375 || e.Z != 8.50000599211262 || e.Yaw != 89.999985 {
				t.Fatalf("first drive %g %g %g", e.X, e.Z, e.Yaw)
			}
		case 24:
			if len(e.creeper.path) != 0 || e.MotionX != -.041040176467165124 || e.Pitch != -3.339312 {
				t.Fatalf("first slide %v %g %g", e.creeper.path, e.MotionX, e.Pitch)
			}
		case 25:
			if e.Pitch != 0 || e.X != 5.383056698853127 {
				t.Fatalf("second slide %g pitch %g", e.X, e.Pitch)
			}
		case 32:
			if e.X != 5.3380864856969685 || e.MotionX != 0 || e.MotionZ != 0 {
				t.Fatalf("stop %g motion %g/%g", e.X, e.MotionX, e.MotionZ)
			}
		}
	}
	// Occlusion breaks the fuse from inside its normal start radius.
	wall := world.Pos{X: 4, Y: 3, Z: 8}
	w.SetBlock(wall, world.Stone)
	e.TickCount++
	s.mobSwellStep(e)
	if e.SwellDir != -1 {
		t.Fatalf("occluded direction %d", e.SwellDir)
	}
	w.SetBlock(wall, world.Air)
	e.TickCount++
	s.mobSwellStep(e)
	if e.SwellDir != 1 {
		t.Fatalf("unobstructed direction %d", e.SwellDir)
	}
	player.setMode(GameModeSpectator)
	e.TickCount++
	s.mobSwellStep(e)
	if e.creeper.target != 0 || e.SwellDir != -1 {
		t.Fatalf("tracking spectator %d direction %d", e.creeper.target, e.SwellDir)
	}
}
