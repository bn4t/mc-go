package server

import (
	"errors"
	"os"
	"testing"
)

func TestNativeWeatherLoadRetryUsesSuccessfulWorld(t *testing.T) {
	for _, tc := range []struct {
		name      string
		clearFile bool
	}{{"clear file", true}, {"missing file", false}} {
		t.Run(tc.name, func(t *testing.T) {
			s := nativeSaveTestServer(t)
			wet := nativeWeatherSnapshot{
				timers: weatherTimers{rain: 12000, thunder: 13000}, raining: true, thundering: true,
			}
			if err := wet.write(s.WorldDir); err != nil {
				t.Fatal(err)
			}
			mapDir := nativeMapDirectory(s.WorldDir)
			if err := os.WriteFile(mapDir, []byte("map directory blocker"), 0o600); err != nil {
				t.Fatal(err)
			}
			checkWeather := func(stage string, want weatherTimers) {
				t.Helper()
				rain, thunder := s.rainLevel(), s.thunderLevel()
				raining, thundering := s.weatherRaining.Load(), s.weatherThunder.Load()
				if s.weatherTimers != want || raining || thundering || rain != 0 || thunder != 0 {
					t.Errorf("%s timers=%+v flags=%t/%t strengths=%g/%g, want dry with timers=%+v",
						stage, s.weatherTimers, raining, thundering, rain, thunder, want)
				}
			}
			var pathErr *os.PathError
			if err := s.LoadWorld(); !errors.As(err, &pathErr) || pathErr.Path != mapDir {
				t.Fatalf("blocked map load returned %v, want failure for %s", err, mapDir)
			}
			checkWeather("failed load", weatherTimers{})
			if err := os.Remove(mapDir); err != nil {
				t.Fatal(err)
			}

			var want weatherTimers
			if tc.clearFile {
				want.clear = 17011
				if err := (nativeWeatherSnapshot{timers: want}).write(s.WorldDir); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Remove(nativeWeatherPath(s.WorldDir)); err != nil {
				t.Fatal(err)
			}
			if err := s.LoadWorld(); err != nil {
				t.Fatal(err)
			}
			checkWeather("successful retry", want)
		})
	}
}
