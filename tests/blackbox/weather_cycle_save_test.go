//go:build blackbox

package blackbox

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestDedicatedWeatherCycleParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			c, stop := startDedicatedWorldRCON(t, jar, dir, target, map[string]string{"pause-when-empty-seconds": "0"}, nil)
			defer c.Close()
			defer stop()
			n := int32(1001)
			check := func(s, want string) { t.Helper(); n++; checkRCONIPv4ReplyWithin(t, c, n, s, want, 40*time.Second) }
			check("tick freeze", "The game is frozen")
			now := dedicatedPauseGameTime(t, c)
			before := now()
			elapsed := int64(0)
			step := func(delta int64) {
				t.Helper()
				elapsed += delta
				check(fmt.Sprintf("tick step %d", delta), fmt.Sprintf("Stepping %d tick(s)", delta))
				waitDedicatedGameTime(t, now, before+elapsed)
			}
			rule := func(value string) {
				t.Helper()
				check("gamerule advance_weather "+value, "Gamerule advance_weather is now set to: "+value)
			}
			snapshot := func(label string) weatherSaveProbeState {
				t.Helper()
				check("save-all flush", "Saving the game (this may take a moment!)Saved the game")
				w := recordWeatherSaveProbe(t, label, filepath.Join(dir, "world"))
				if got := now(); got != before+elapsed {
					t.Fatalf("%s age %d, want %d", label, got, before+elapsed)
				}
				return w
			}
			expect := func(label string, want weatherSaveProbeState) {
				t.Helper()
				if got := snapshot(label); got != want {
					t.Fatalf("%s saved %+v, want %+v", label, got, want)
				}
			}

			// A fresh world seeds two independent dry delays on its first
			// admitted tick. The number of ticks before the freeze varies.
			step(1)
			if w := snapshot("initial"); w.clear != 0 || w.raining != 0 || w.thundering != 0 || w.rain <= 0 || w.thunder <= 0 || w.rain > 180000 || w.thunder > 180000 {
				t.Fatalf("initial weather %+v", w)
			}
			for _, tc := range []struct{ mode, reply string }{{"rain", "Set the weather to rain"}, {"thunder", "Set the weather to rain & thunder"}, {"clear", "Set the weather to clear"}} {
				rule("false")
				check("weather "+tc.mode+" 3t", tc.reply)
				set := weatherSaveProbeState{rain: 3, thunder: 3, raining: 1}
				if tc.mode == "thunder" {
					set.thundering = 1
				}
				if tc.mode == "clear" {
					set = weatherSaveProbeState{clear: 3}
				}
				expect(tc.mode+"-set", set)
				step(5)
				expect(tc.mode+"-held", set)
				rule("true")

				// Preserve the zero timer at expiration. A clear interval
				// primes both flags to turn on one tick after clear reaches zero.
				for i := int32(1); i <= 3; i++ {
					step(1)
					want := set
					want.rain, want.thunder = 3-i, 3-i
					if tc.mode == "clear" {
						want = weatherSaveProbeState{clear: 3 - i, rain: 1, thunder: 1}
					} else if i == 3 {
						want.raining = 0
						want.thundering = 1 - set.thundering
					}
					expect(fmt.Sprintf("%s-%d", tc.mode, i), want)
				}
				phase := weatherSaveProbeState{thundering: 1 - set.thundering}
				drawAt := int32(4)
				if tc.mode == "clear" {
					phase.raining = 1
					step(1)
					expect("clear-4", phase)
					drawAt = 5
				}
				step(1)
				draw := snapshot(fmt.Sprintf("%s-%d", tc.mode, drawAt))
				rainMax := int32(180000)
				if phase.raining == 1 {
					rainMax = 24000
				}
				thunderMin, thunderMax := int32(12000), int32(180000)
				if phase.thundering == 1 {
					thunderMin, thunderMax = 3600, 15600
				}
				if draw.clear != 0 || draw.raining != phase.raining || draw.thundering != phase.thundering ||
					draw.rain < 12000 || draw.rain > rainMax || draw.thunder < thunderMin || draw.thunder > thunderMax {
					t.Fatalf("%s next phase %+v, want flags %+v and counters in 12000..%d and %d..%d", tc.mode, draw, phase, rainMax, thunderMin, thunderMax)
				}
				if drawAt == 4 {
					step(1)
					draw.rain--
					draw.thunder--
					expect(tc.mode+"-5", draw)
				}
				step(7)
				draw.rain -= 7
				draw.thunder -= 7
				expect(tc.mode+"-12", draw)
				rule("false")
				step(7)
				expect(tc.mode+"-held-again", draw)
			}
		})
	}
}
