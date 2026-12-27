package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestInterruptedSleepTimer(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "Interrupted")
	p.active.Store(true)
	p.setMode(GameModeSurvival)
	s.simulationAction(func() {
		s.setDayTime(18000)
		s.gameRules["minecraft:players_sleeping_percentage"] = "101"
		enter := func() {
			t.Helper()
			occupyTestBed(t, s, p)
			p.sleepTicks.Store(65)
		}
		check := func(asleep bool, ticks int32) {
			t.Helper()
			if p.sleeping.Load() != asleep || p.sleepTicks.Load() != ticks {
				t.Fatalf("sleep=%v timer=%d, want %v and %d", p.sleeping.Load(), p.sleepTicks.Load(), asleep, ticks)
			}
		}
		enter()
		s.stopSleeping(p, wakeNormal)
		check(false, 100)
		s.sleepTickStep()
		check(false, 101)

		enter()
		p.invulnTicks = 18
		p.lastHurt = 2
		for _, v := range []float32{0, 2} {
			if dmg, ok := s.applyPlayerHit(p, v, component{}, damageSource{typeName: "generic"}); ok || dmg != 0 {
				t.Fatalf("hit %v applied %v, accepted %v", v, dmg, ok)
			}
			if v == 0 {
				check(true, 65)
			} else {
				check(false, 0)
			}
		}

		enter()
		s.setSilentBlock(p.dimension(), world.Pos{X: 10, Y: -60, Z: 11}, world.Air)
		s.sleepTickStep()
		check(false, 0)
		x, y, z, _, _, _ := p.Pos()
		if x != 10.5 || y != -59.3125 || z != 11.5 {
			t.Fatalf("missing head moved player to %v %v %v", x, y, z)
		}

		enter()
		if !s.changePlayerGameModeOwned(p, GameModeSpectator) {
			t.Fatal("mode change failed")
		}
		check(true, 65)
		s.sleepTickStep()
		check(false, 0)
	})
}

func TestRelativeTeleportAfterBedExit(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "MoveInBed")
	p.active.Store(true)
	p.setMode(GameModeSurvival)
	s.simulationAction(func() {
		s.setDayTime(18000)
		occupyTestBed(t, s, p)
		p.sleepTicks.Store(42)
		flags := tpRelMask([]string{"~1", "~", "~2"}, nil, true)
		s.tpMove(&dataEntity{sess: p}, 11.5, -59.3125, 13.5, nil, dimOverworld, flags)
		x, y, z, yaw, pitch, _ := p.Pos()
		if p.sleeping.Load() || p.sleepTicks.Load() != 0 || x != 10.5 || y != -60 || z != 13.5 || yaw != -90 || pitch != 0 {
			t.Fatalf("post-wake position %v %v %v angles %v %v, asleep=%v ticks=%d", x, y, z, yaw, pitch, p.sleeping.Load(), p.sleepTicks.Load())
		}
	})
}
