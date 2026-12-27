package server

import "testing"

func TestWeatherTimerPhases(t *testing.T) {
	const rule = "minecraft:advance_weather"
	s := &Server{gameRules: map[string]string{rule: "false"}, rng: newRandState(1543)}
	s.setWeatherDurationOwned(1, true, false)
	seed := s.rng.seed.Load()
	for range 12 {
		s.weatherTickStep()
	}
	if s.weatherTimers != (weatherTimers{rain: 1, thunder: 1}) || !s.weatherRaining.Load() || s.weatherThunder.Load() || s.rainLevel() <= 0 || s.thunderLevel() != 0 {
		t.Fatalf("held rain %+v, rain %f thunder %f", s.weatherTimers, s.rainLevel(), s.thunderLevel())
	}
	s.gameRules[rule] = "true"
	s.weatherTickStep()
	if s.weatherTimers != (weatherTimers{}) || s.weatherRaining.Load() || !s.weatherThunder.Load() || s.rng.seed.Load() != seed {
		t.Fatalf("at expiration %+v", s.weatherTimers)
	}
	// Check draw order and that freezing a pending draw consumes nothing.
	s.gameRules[rule] = "false"
	s.weatherTickStep()
	if s.weatherTimers != (weatherTimers{}) || s.rng.seed.Load() != seed {
		t.Fatal("held zero consumed a weather draw")
	}
	control := &Server{rng: newRandState(1543)}
	thunder := control.defaultWeatherTicks("thunder")
	rain := control.defaultWeatherTicks("clear")
	s.gameRules[rule] = "true"
	s.weatherTickStep()
	if s.weatherTimers != (weatherTimers{rain: rain, thunder: thunder}) || s.rng.seed.Load() != control.rng.seed.Load() {
		t.Fatalf("phase %+v, want rain %d thunder %d", s.weatherTimers, rain, thunder)
	}
}

func TestWeatherIndependentCounters(t *testing.T) {
	s := &Server{rng: newRandState(55)}
	// A native save can have a positive clear countdown with active flags.
	s.weatherTimers = weatherTimers{clear: 1, rain: 8, thunder: 15}
	s.weatherRaining.Store(true)
	s.advanceWeatherTimers()
	if s.weatherTimers != (weatherTimers{thunder: 1}) || s.weatherRaining.Load() || s.weatherThunder.Load() {
		t.Fatalf("clear overlap %+v", s.weatherTimers)
	}
	s.advanceWeatherTimers()
	delay := s.weatherTimers.rain
	if delay < 12000 || delay > 180000 || s.weatherTimers.thunder != 0 || s.weatherRaining.Load() || !s.weatherThunder.Load() {
		t.Fatalf("first independent transition %+v", s.weatherTimers)
	}
	s.advanceWeatherTimers()
	if s.weatherTimers.rain != delay-1 || s.weatherTimers.thunder < 3600 || s.weatherTimers.thunder > 15600 {
		t.Fatalf("independent reset %+v", s.weatherTimers)
	}
}
