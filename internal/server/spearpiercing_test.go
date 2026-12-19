package server

import (
	"bytes"
	"testing"

	"mc-go/internal/world"
)

func TestSpearPiercingCharge(t *testing.T) {
	s := simulationTestServer(t)
	s.GameMode = GameModeSurvival
	sess, _ := enforceSession(t, s, "Jab")
	sess.setPos(.5, -60, .5, 0, 0, true)
	sess.loaded.Store(true)
	sess.setStack(slotHotbarStart, ItemStack{ID: world.ItemIDs["wooden_spear"], Count: 1})
	victim := spearClockVictim(s)
	jab := actionPacket(t, actionStab)
	// Wooden spears have a 13 tick delay. A five tick lead makes tick 8
	// eligible, while damage still uses the partial charge at tick 8.5.
	sess.attackTicker = 7
	s.routePlayerAction(sess, jab)
	if sess.attackTicker != 7 || victim.Health != 100 {
		t.Fatal("early jab consumed charge or hurt the target")
	}
	sess.attackTicker = 8
	scale := float32(8.5 / 13.0)
	want := float32(100) - (.2 + .8*scale*scale)
	s.routePlayerAction(sess, jab)
	if sess.attackTicker != 0 || victim.Health != want {
		t.Fatalf("ticker %d health %v, want 0 and %v", sess.attackTicker, victim.Health, want)
	}
	sess.attackTicker = 20
	sess.setStack(slotHotbarStart, ItemStack{ID: world.ItemIDs["iron_sword"], Count: 1})
	s.routePlayerAction(sess, jab)
	if sess.attackTicker != 20 || victim.Health != want {
		t.Fatal("non-spear performed a jab")
	}
}

func TestSpearPiercingReach(t *testing.T) {
	s := simulationTestServer(t)
	s.GameMode = GameModeSurvival
	sess, _ := enforceSession(t, s, "Reach")
	sess.setPos(.5, -60, .5, 0, 0, true)
	victim := spearClockVictim(s)
	victim.Z = 5.6
	dir := [3]float64{0, 0, 1}
	check := func(stage string, want bool) {
		t.Helper()
		hits := s.piercingTargets(sess, dir)
		if len(hits) > 1 || (len(hits) == 1) != want || (want && hits[0].entity != victim) {
			t.Fatalf("%s: %d targets, want hit=%t", stage, len(hits), want)
		}
	}
	check("stationary", false)
	sess.lastDelta = [3]float64{.4, 0, -.3}
	check("away", false)
	sess.lastDelta = [3]float64{0, 0, .3}
	check("forward", true)
	s.world.SetBlock(world.Pos{X: 0, Y: -59, Z: 3}, world.Stone)
	check("occluded", false)
	s.world.SetBlock(world.Pos{X: 0, Y: -59, Z: 3}, world.Air)
	sess.lastDelta = [3]float64{}
	sess.setMode(GameModeCreative)
	check("creative", true)
}

func TestSpearPiercingPlayerSelection(t *testing.T) {
	s := simulationTestServer(t)
	s.GameMode = GameModeSurvival
	a, _ := enforceSession(t, s, "Attacker")
	v, _ := enforceSession(t, s, "Victim")
	a.setPos(.5, -60, .5, 0, 0, true)
	v.setPos(.5, -60, 4.5, 0, 0, true)
	e := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld, X: .5, Y: -60, Z: 4.5})
	v.setEntityID(e.ID)
	check := func(stage string, want bool) {
		t.Helper()
		hits := s.piercingTargets(a, [3]float64{0, 0, 1})
		if !want && len(hits) == 0 {
			return
		}
		if want && len(hits) == 1 && hits[0].player == v && hits[0].entity == e {
			return
		}
		t.Fatalf("%s: %d targets, want victim=%t", stage, len(hits), want)
	}
	check("standing", true)
	e.Pose = 1
	check("swimming below the ray", false)
	e.Pose = 0
	v.collisionScale = .5
	check("half height", false)
	v.collisionScale = 1
	a.riding.Store(42)
	v.riding.Store(42)
	check("shared vehicle", false)
	v.riding.Store(43)
	check("separate vehicles", true)
	v.dead = true
	check("death screen", false)
}

func TestSpearPiercingRestoresPlayerMotion(t *testing.T) {
	s := simulationTestServer(t)
	v, _ := enforceSession(t, s, "Airborne")
	v.setPos(.5, -59, 4.5, 0, 0, false)
	e := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld, MotionX: .2, MotionY: -.25, MotionZ: .1, HurtMarked: true})
	v.setEntityID(e.ID)
	s.spearPlayerMotion(v, e, 0)
	if e.HurtMarked || e.MotionX != .2 || e.MotionY != -.25 || e.MotionZ != .1 {
		t.Fatal("direct impulse changed the victim's stored motion or left a pending hurt update")
	}
	select {
	case p := <-v.sendCh:
		if p.id != IDPlayEntityMotion || !bytes.Equal(p.data, encodeEntityMotion(e.ID, .1, -.25, .05+mobHurtKnockbackStrength)) {
			t.Fatalf("victim impulse %#x %x", p.id, p.data)
		}
	default:
		t.Fatal("missing direct impulse")
	}
}
