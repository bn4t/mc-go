package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestTrackedCommandTeleport(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "TrackCommand", .5, 162, .5)
	s.simulationAction(func() {
		e := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld, javaPlayer: sess, X: .5, Y: 162, Z: .5})
		sess.setEntityID(e.ID)
		s.latchSyncBaseline(e)
		e.SyncCount, e.teleportDelay = 13, 7
		teleport := func(x float64) {
			t.Helper()
			pose := sess.position()
			pose.X, pose.OnGround = x, true
			if !s.teleportPlayerRecordWithSyncOwned(&sess.playerRecord, pose, pose, 0, true) || sess.position() != pose || e.X != x || !e.Grounded {
				t.Fatal("owner pose was not committed at command time")
			}
		}
		// Two commands before the same interval retain the original base.
		teleport(1.5)
		teleport(2.5)
		old := [3]float64{.5, 162, .5}
		if sess.trackedBodyPosition != old || e.wasOnGround || e.teleportDelay != 7 || e.syncPX != mobFixed(.5) {
			t.Fatal("command changed observer state before the interval")
		}
		s.playerHeadTrackingTick(sess)
		if sess.trackedBodyPosition != old || e.wasOnGround || e.MotionY != -.0784000015258789 || e.teleportDelay != 7 {
			t.Fatalf("first frame base=%v sent ground=%t vy=%v delay=%d", sess.trackedBodyPosition, e.wasOnGround, e.MotionY, e.teleportDelay)
		}
		s.playerHeadTrackingTick(sess)
		if sess.trackedBodyPosition != [3]float64{2.5, 162, .5} || !e.wasOnGround || e.Grounded || e.teleportDelay != 0 || e.syncPX != mobFixed(2.5) {
			t.Fatal("next interval did not publish the final grounded destination before descent")
		}
		s.playerHeadTrackingTick(sess)
		if !e.wasOnGround || e.MotionY != -.230527368912964 {
			t.Fatalf("airborne state before the next send: sent ground=%t vy=%v", e.wasOnGround, e.MotionY)
		}
		s.playerHeadTrackingTick(sess)
		if e.wasOnGround || e.teleportDelay != 0 || e.SyncCount != 17 {
			t.Fatal("airborne transition did not reset the absolute timer on its own interval")
		}
	})
}

func TestTrackedCommandTeleportEcho(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "EchoCommand", .5, 162, .5)
	s.simulationAction(func() {
		e := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld, javaPlayer: sess, X: .5, Y: 162, Z: .5, Grounded: true})
		sess.setEntityID(e.ID)
		s.latchSyncBaseline(e)
		e.SyncCount, e.teleportDelay = 13, 7
		pose := sess.position()
		pose.X, pose.Y, pose.OnGround = 1.5, 172, true
		if !s.teleportPlayerRecordWithSyncOwned(&sess.playerRecord, pose, pose, 0, true) {
			t.Fatal("command rejected")
		}
		pose.OnGround = false
		if !s.applyPlayerMoveOwned(sess, pose) || sess.position() != pose || e.Grounded {
			t.Fatal("owner did not accept airborne echo")
		}
		old := [3]float64{.5, 162, .5}
		if sess.trackedBodyPosition != old || !e.wasOnGround || e.teleportDelay != 7 || e.playerBodyTracker() != sess {
			t.Fatal("echo replaced observer base before the interval")
		}
		s.playerHeadTrackingTick(sess)
		if sess.trackedBodyPosition != old || !e.wasOnGround || e.MotionY != -.0784000015258789 || e.teleportDelay != 7 {
			t.Fatalf("first frame base=%v sent ground=%t vy=%v delay=%d", sess.trackedBodyPosition, e.wasOnGround, e.MotionY, e.teleportDelay)
		}
		s.playerHeadTrackingTick(sess)
		if sess.trackedBodyPosition != [3]float64{1.5, 172, .5} || e.wasOnGround || e.teleportDelay != 0 || e.MotionY != -.1552320045166016 {
			t.Fatal("next interval missed the airborne position or interrupted descent")
		}
	})
}

func TestTrackedCommandTeleportDelayedEcho(t *testing.T) {
	for _, age := range []int64{1, 2} {
		s := simulationTestServer(t)
		t.Cleanup(s.Stop)
		sess := placeSession(t, s, "LateEcho", .5, 162, .5)
		s.simulationAction(func() {
			s.world.SetBlock(world.Pos{X: 1, Y: 161}, world.Stone)
			sess.setMode(GameModeSurvival)
			e := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld, javaPlayer: sess, X: .5, Y: 162, Z: .5, Grounded: true})
			sess.setEntityID(e.ID)
			s.latchSyncBaseline(e)
			// Put the report on a due interval, before or after first contact.
			e.SyncCount = 16 - age
			pose := sess.position()
			pose.X = 1.5
			if !s.teleportPlayerRecordWithSyncOwned(&sess.playerRecord, pose, pose, 0, true) {
				t.Fatal("command rejected")
			}
			for range age {
				s.playerHeadTrackingTick(sess)
			}
			const vy = -.0784000015258789
			if !e.Grounded || !e.wasOnGround || e.MotionY != vy {
				t.Fatalf("age %d before report: ground=%t sent=%t vy=%v", age, e.Grounded, e.wasOnGround, e.MotionY)
			}
			pose.OnGround = false
			if !s.applyPlayerMoveOwned(sess, pose) || sess.position() != pose || e.Grounded || !e.wasOnGround || e.MotionY != vy {
				t.Fatalf("age %d report preempted tracking or lost descent", age)
			}
			s.playerHeadTrackingTick(sess)
			if !e.Grounded || !sess.position().OnGround || e.wasOnGround || e.MotionY != vy || e.teleportDelay != 0 {
				t.Fatalf("age %d contact did not follow the airborne update", age)
			}
			s.playerHeadTrackingTick(sess)
			if e.wasOnGround {
				t.Fatalf("age %d reported contact before the next interval", age)
			}
			s.playerHeadTrackingTick(sess)
			if !e.wasOnGround || e.teleportDelay != 0 || e.MotionY != vy {
				t.Fatalf("age %d missing grounded update", age)
			}
		})
	}
}

func TestTrackedCommandTeleportStepOffEdge(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "StepOff", .5, 162, .5)
	s.simulationAction(func() {
		s.world.SetBlock(world.Pos{X: 1, Y: 161}, world.Stone)
		sess.setMode(GameModeSurvival)
		e := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld, javaPlayer: sess, X: .5, Y: 162, Z: .5, Grounded: true})
		sess.setEntityID(e.ID)
		s.latchSyncBaseline(e)
		e.SyncCount = 13
		pose := sess.position()
		pose.X = 1.5
		if !s.teleportPlayerRecordWithSyncOwned(&sess.playerRecord, pose, pose, 0, true) {
			t.Fatal("command rejected")
		}
		// The player walks past support before the first tracking pass.
		pose.X = 2.5
		if !s.applyPlayerMoveOwned(sess, pose) || !sess.pendingTeleportAt(pose) {
			t.Fatal("accepted step did not carry the pending gravity step")
		}
		s.playerHeadTrackingTick(sess)
		if sess.trackedBodyPosition != [3]float64{.5, 162, .5} || e.MotionY != -.0784000015258789 || !e.Grounded {
			t.Fatalf("initial step base %v vy %g grounded %t", sess.trackedBodyPosition, e.MotionY, e.Grounded)
		}
		s.playerHeadTrackingTick(sess)
		if sess.trackedBodyPosition != [3]float64{2.5, 162, .5} || !e.wasOnGround || e.Grounded || sess.position().OnGround || e.MotionY != -.1552320045166016 {
			t.Fatal("tracking did not sample the new position before the fall")
		}
		s.playerHeadTrackingTick(sess)
		s.playerHeadTrackingTick(sess)
		if e.wasOnGround || e.teleportDelay != 0 {
			t.Fatal("missing airborne transition at next interval")
		}
	})
}

func TestTrackedCommandTeleportRise(t *testing.T) {
	checkTrackedCommandTeleportRise(t, false)
}

func TestTrackedCommandTeleportJumpFollowup(t *testing.T) {
	checkTrackedCommandTeleportRise(t, true)
}

func checkTrackedCommandTeleportRise(t *testing.T, splitRise bool) {
	t.Helper()
	for age := int64(0); age <= 2; age++ {
		s := simulationTestServer(t)
		t.Cleanup(s.Stop)
		sess := placeSession(t, s, "JumpAfterTP", .5, 162, .5)
		s.simulationAction(func() {
			sess.setMode(GameModeSurvival)
			e := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld, javaPlayer: sess, X: .5, Y: 162, Z: .5, Grounded: true})
			sess.setEntityID(e.ID)
			s.latchSyncBaseline(e)
			// The input arrives between regular observer updates in all cases.
			e.SyncCount = 13 - age
			pose := sess.position()
			pose.X, pose.Y = 1.5, 166
			if !s.teleportPlayerRecordWithSyncOwned(&sess.playerRecord, pose, pose, 0, true) {
				t.Fatal("command rejected")
			}
			for range age {
				s.playerHeadTrackingTick(sess)
			}
			base := sess.trackedBodyPosition
			if splitRise {
				pose.Y, pose.OnGround = 166.0625, false
				if !s.applyPlayerMoveOwned(sess, pose) || sess.position() != pose || sess.trackedBodyPosition != base || !e.wasOnGround {
					t.Fatalf("age %d: first rise changed the observer base or failed to commit", age)
				}
			}
			pose.Y, pose.OnGround = 166.375, false
			if !s.applyPlayerMoveOwned(sess, pose) || sess.position() != pose || sess.trackedBodyPosition != base || !e.wasOnGround {
				t.Fatalf("age %d: rise not committed independently of observer", age)
			}
			const impulse = 0.41999998688697815
			if age == 2 {
				if e.MotionY != -.1552320045166016 || sess.exhaustion != 0 {
					t.Fatalf("late rise restarted jump: vy=%g exhaustion=%g", e.MotionY, sess.exhaustion)
				}
				s.playerHeadTrackingTick(sess)
				if e.MotionY != -.230527368912964 || !e.wasOnGround || sess.trackedBodyPosition != base {
					t.Fatal("late rise interrupted descent or forced tracking")
				}
				return
			}
			if e.MotionY != impulse || sess.exhaustion != .05 {
				t.Fatalf("age %d: jump vy=%g exhaustion=%g", age, e.MotionY, sess.exhaustion)
			}
			s.playerHeadTrackingTick(sess)
			if e.SentMotionY != impulse || e.MotionY != .33319999363422365 || e.wasOnGround || e.SyncCount != 14 || sess.trackedBodyPosition != [3]float64{1.5, 166.375, .5} {
				t.Fatalf("age %d: sent vy=%g current vy=%g sent ground=%t base=%v", age, e.SentMotionY, e.MotionY, e.wasOnGround, sess.trackedBodyPosition)
			}
		})
	}
}

func TestTrackedCommandTeleportJumpReturn(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "JumpReturn", .5, 162, .5)
	s.simulationAction(func() {
		s.world.SetBlock(world.Pos{X: 1, Y: 165}, world.Stone)
		sess.setMode(GameModeSurvival)
		e := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld, javaPlayer: sess, X: .5, Y: 162, Z: .5, Grounded: true})
		sess.setEntityID(e.ID)
		s.latchSyncBaseline(e)
		e.SyncCount = 12
		pose := sess.position()
		pose.X, pose.Y, pose.OnGround = 1.5, 166, true
		if !s.teleportPlayerRecordWithSyncOwned(&sess.playerRecord, pose, pose, 0, true) {
			t.Fatal("command rejected")
		}
		rise := pose
		rise.Y, rise.OnGround = 166.0625, false
		if !s.applyPlayerMoveOwned(sess, rise) || !s.applyPlayerMoveOwned(sess, pose) {
			t.Fatal("jump or return rejected")
		}
		const impulse = 0.41999998688697815
		if sess.position() != pose || !e.Grounded || e.MotionY != impulse || sess.exhaustion != .05 {
			t.Fatalf("return pose=%+v ground=%t vy=%g exhaustion=%g", sess.position(), e.Grounded, e.MotionY, sess.exhaustion)
		}
		s.playerHeadTrackingTick(sess)
		if !e.wasOnGround || e.SentMotionY != impulse || sess.trackedBodyPosition != [3]float64{1.5, 166, .5} {
			t.Fatalf("takeoff packet ground=%t vy=%g base=%v", e.wasOnGround, e.SentMotionY, sess.trackedBodyPosition)
		}
		if e.Grounded || sess.position().OnGround || e.MotionY != .33319999363422365 {
			t.Fatalf("after takeoff ground=%t vy=%g", e.Grounded, e.MotionY)
		}
		s.playerHeadTrackingTick(sess)
		if !e.wasOnGround || e.MotionY != .24813599859094576 {
			t.Fatalf("between intervals ground=%t vy=%g", e.wasOnGround, e.MotionY)
		}
		s.playerHeadTrackingTick(sess)
		if e.wasOnGround || e.MotionY != .16477328182606651 {
			t.Fatalf("next pass ground=%t vy=%g", e.wasOnGround, e.MotionY)
		}
		// The first downward step meets stone at offset six. The tracker
		// has already sampled the airborne pose for that interval.
		for range 4 {
			s.playerHeadTrackingTick(sess)
		}
		if !e.Grounded || !sess.position().OnGround || e.wasOnGround {
			t.Fatalf("contact ground=%t observer ground=%t vy=%g", e.Grounded, e.wasOnGround, e.MotionY)
		}
		s.playerHeadTrackingTick(sess)
		s.playerHeadTrackingTick(sess)
		if !e.wasOnGround {
			t.Fatal("ground contact missing on next tracking pass")
		}
	})
}
