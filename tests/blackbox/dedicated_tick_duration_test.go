//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedTickDurationParity(t *testing.T) {
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "0"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			control, stop := startDedicatedWorldRCON(t, jar, t.TempDir(), target, settings, nil)
			checkRCONIPv4Reply(t, control, 81, "tick freeze", "The game is frozen")
			gameTime := dedicatedPauseGameTime(t, control)
			age := gameTime()
			steps := []struct {
				command string
				ticks   int64
				reply   string
			}{
				{"tick step", 1, "Stepping 1 tick(s)"},
				{"tick step 1t", 1, "Stepping 1 tick(s)"},
				{"tick step 0.075s", 2, "Stepping 2 tick(s)"},
				{"tick step .00005d", 1, "Stepping 1 tick(s)"},
				{"tick step 0.5t", 1, "Stepping 1 tick(s)"},
			}
			for i, step := range steps {
				checkRCONIPv4Reply(t, control, 82+int32(i), step.command, step.reply)
				age += step.ticks
				waitDedicatedGameTime(t, gameTime, age)
			}
			rejected := []struct {
				command string
				reply   string
			}{
				{"tick step 0.49t", "The tick count must not be less than 1: found 0...step 0.49t<--[HERE]"},
				{"tick step -1t", "The tick count must not be less than 1: found -1...k step -1t<--[HERE]"},
				{"tick step 1e1", "Invalid unit...k step 1e1<--[HERE]"},
				{"tick step 1.2.3t", "Invalid float '1.2.3'tick step 1.2.3t<--[HERE]"},
				{"tick step +1t", "Expected floattick step +1t<--[HERE]"},
				{"tick step 1t!", "Expected whitespace to end one argument, but found trailing data...ck step 1t!<--[HERE]"},
				{"tick step 1t extra", "Incorrect argument for command...k step 1t extra<--[HERE]"},
				{"tick sprint 0.49t extra", "The tick count must not be less than 1: found 0...rint 0.49t extra<--[HERE]"},
				{"tick sprint 1q extra", "Invalid unit... sprint 1q extra<--[HERE]"},
			}
			for i, test := range rejected {
				checkRCONIPv4Reply(t, control, 90+int32(i), test.command, test.reply)
			}
			waitDedicatedGameTime(t, gameTime, age)
			checkRCONIPv4ReplyWithin(t, control, 99, "tick sprint .075s", "The game is sprinting", 15*time.Second)
			stop()
		})
	}
}
