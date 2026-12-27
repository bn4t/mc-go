package server

import "testing"

func TestSleepRosterThresholds(t *testing.T) {
	for _, c := range []struct{ players, percent, want int64 }{
		{0, 0, 1}, {1, 0, 1}, {2, 50, 1}, {2, 51, 2}, {3, 33, 1}, {3, 34, 2}, {2, 100, 2}, {2, 101, 3},
	} {
		if got := (sleepCount{eligible: c.players}).required(c.percent); got != c.want {
			t.Errorf("%d players at %d%% require %d, want %d", c.players, c.percent, got, c.want)
		}
	}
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
			p.sleeping.Store(true)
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
