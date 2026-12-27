package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestSleepRosterThresholds(t *testing.T) {
	for _, c := range []struct{ players, percent, want int64 }{
		{0, 0, 1}, {1, 0, 1}, {2, 50, 1}, {2, 51, 2}, {3, 33, 1}, {3, 34, 2}, {2, 100, 2}, {2, 101, 3},
	} {
		if got := (sleepCount{eligible: c.players}).required(c.percent); got != c.want {
			t.Errorf("%d players at %d%% require %d, want %d", c.players, c.percent, got, c.want)
		}
	}
}

func occupyTestBed(t *testing.T, s *Server, p *Session) {
	t.Helper()
	p.setPos(10.5, -60, 9.5, 0, 0, true)
	for i, part := range []string{"foot", "head"} {
		b, ok := world.BlockStateOf("red_bed", map[string]string{"facing": "south", "part": part, "occupied": "false"})
		if !ok {
			t.Fatal(part)
		}
		s.setSilentBlock(p.dimension(), world.Pos{X: 10, Y: -60, Z: 10 + i}, b)
	}
	s.useBed(p, world.Pos{X: 10, Y: -60, Z: 10})
	if !p.sleeping.Load() {
		t.Fatal("bed entry rejected")
	}
}

func TestIndividualDaylightWake(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "Daybreak")
	p.active.Store(true)
	p.setMode(GameModeSurvival)
	s.simulationAction(func() {
		s.gameRules["minecraft:players_sleeping_percentage"] = "101"
		for _, v := range [][2]int64{{12523, 12522}, {23477, 23478}} {
			s.setDayTime(v[0])
			occupyTestBed(t, s, p)
			s.sleepTickStep()
			if !p.sleeping.Load() || p.sleepTicks.Load() != 1 {
				t.Fatalf("unexpected wake at %d", v[0])
			}
			s.setDayTime(v[1])
			s.sleepTickStep()
			if p.sleeping.Load() || s.dayTime() != v[1] {
				t.Fatalf("expected individual wake at %d", v[1])
			}
			for _, z := range []int{10, 11} {
				b := p.dimension().w.GetBlock(world.Pos{X: 10, Y: -60, Z: z})
				if occ, ok := world.StateProperty(b, "occupied"); !ok || occ != "false" {
					t.Fatalf("bed cell %d occupied=%s", z, occ)
				}
			}
		}
	})
}

func TestFrozenSleepClockRules(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "Rested")
	p.active.Store(true)
	p.setMode(GameModeSurvival)
	s.simulationAction(func() {
		for _, tc := range []struct {
			advance string
			day     int64
		}{{"false", 18000}, {"true", 24000}} {
			s.gameRules["minecraft:advance_time"] = tc.advance
			s.gameRules["minecraft:players_sleeping_percentage"] = "101"
			s.setDayTime(18000)
			occupyTestBed(t, s, p)
			p.sleepTicks.Store(99)
			age := s.TickCount()
			s.sleepTickStep()
			if !p.sleeping.Load() || p.sleepTicks.Load() != 100 || s.dayTime() != 18000 {
				t.Fatalf("held sleeper %t at timer %d and time %d", p.sleeping.Load(), p.sleepTicks.Load(), s.dayTime())
			}
			s.gameRules["minecraft:players_sleeping_percentage"] = "100"
			s.sleepTickStep()
			if p.sleeping.Load() || p.sleepTicks.Load() != 100 || s.dayTime() != tc.day || s.TickCount() != age {
				t.Fatalf("advance_time %s, asleep %t timer %d day %d age %d, want awake timer 100 day %d age %d", tc.advance, p.sleeping.Load(), p.sleepTicks.Load(), s.dayTime(), s.TickCount(), tc.day, age)
			}
		}
	})
}
