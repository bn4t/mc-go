package server

import "testing"

func TestWeatherCommandTimers(t *testing.T) {
	s := &Server{rng: newRandState(193), activeCommandSource: &commandSourceFrame{level: 4}}
	run := func(args ...string) reply { return s.runWeather(neutralCommandActor, args) }
	for _, tc := range []struct {
		arg   string
		ticks int32
	}{
		{"3", 3}, {"3t", 3}, {".5", 1}, {"0.05s", 1}, {"1.5s", 30}, {"2d", 48000}, {"2147483647", 2147483647},
	} {
		r := run("thunder", tc.arg)
		want := weatherTimers{rain: tc.ticks, thunder: tc.ticks}
		if r.fail != nil || !r.hasResult || r.result != int(tc.ticks) || s.weatherTimers != want || !s.weatherThunder.Load() || !s.weatherRaining.Load() {
			t.Errorf("%s result %d timers %+v", tc.arg, r.result, s.weatherTimers)
		}
	}
	before, seed := s.weatherTimers, s.rng.seed.Load()
	for _, arg := range []string{"-.5", "0", ".4", "1m", "2e4", "nope", "1.2.3s", "2t!"} {
		if r := run("clear", arg); r.fail == nil || s.weatherTimers != before || !s.weatherThunder.Load() || !s.weatherRaining.Load() || s.rng.seed.Load() != seed {
			t.Errorf("%q changed weather or was accepted", arg)
		}
	}
	for _, tc := range []struct {
		mode   string
		lo, hi int32
	}{
		{"clear", 12000, 180000}, {"rain", 12000, 24000}, {"thunder", 3600, 15600},
	} {
		values := map[int32]bool{}
		for range 64 {
			r := run(tc.mode)
			v := s.weatherTimers.rain
			if tc.mode == "clear" {
				v = s.weatherTimers.clear
			}
			if r.fail != nil || !r.hasResult || r.result != -1 || v < tc.lo || v > tc.hi {
				t.Fatalf("%s result %d duration %d", tc.mode, r.result, v)
			}
			values[v] = true
		}
		if len(values) < 2 {
			t.Errorf("%s always produced the same duration", tc.mode)
		}
	}
}
