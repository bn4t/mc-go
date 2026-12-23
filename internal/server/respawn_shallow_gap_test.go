package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestRespawnShallowGapMotion(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "FallingBody", .5, 160.1, .5)
	s.simulationAction(func() {
		s.world.SetBlock(world.Pos{Y: 159}, world.Stone)
		sess.setMode(GameModeSurvival)
		sess.setPos(.5, 160.1, .5, 170, 0, false)
		e := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld, javaPlayer: sess, X: .5, Y: 160.1, Z: .5, Yaw: 170})
		sess.setEntityID(e.ID)
		s.latchSyncBaseline(e)
		sess.respawnHealthDirty = true
		const low = -0.0784000015258789
		const high = -0.1552320045166016
		for i := 1; i <= 6; i++ {
			s.playerHeadTrackingTick(sess)
			vy, ground := low, i > 1
			if i%2 == 0 {
				vy, ground = high, false
			}
			if e.MotionY != vy || e.Grounded != ground || sess.position().OnGround != ground {
				t.Fatalf("frame %d Y motion %v ground %t pose %t want %v %t", i, e.MotionY, e.Grounded, sess.position().OnGround, vy, ground)
			}
			if i == 2 {
				report := sess.position()
				report.OnGround = true
				if !s.applyPlayerMoveOwned(sess, report) || !e.Grounded || e.wasOnGround || e.MotionY != high {
					t.Fatalf("ground report lost motion or preempted tracker: motion %v ground %t published %t", e.MotionY, e.Grounded, e.wasOnGround)
				}
			}
			if e.wasOnGround != (i == 3 || i == 4) {
				t.Fatalf("frame %d observer ground %t", i, e.wasOnGround)
			}
		}
	})
}
