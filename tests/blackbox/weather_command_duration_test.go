//go:build blackbox

package blackbox

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var weatherCommandCases = []struct{ command, want string }{
	{"weather", "Unknown or incomplete command. See below for errorweather<--[HERE]"},
	{"weather ", "Incorrect argument for commandweather <--[HERE]"},
	{"weather  ", "Incorrect argument for commandweather  <--[HERE]"},
	{"weather bad", "Incorrect argument for commandweather bad<--[HERE]"},
	{"weather Clear", "Incorrect argument for commandweather Clear<--[HERE]"},
	{"weather sun 20", "Incorrect argument for commandweather sun 20<--[HERE]"},
	{"weather rain\t", "Incorrect argument for commandweather rain\t<--[HERE]"},
	{"weather rain\t2", "Incorrect argument for commandweather rain\t2<--[HERE]"},
	{"weather  rain 2", "Incorrect argument for commandweather  rain 2<--[HERE]"},
	{"weather rain  2", "Expected float...ther rain  2<--[HERE]"},
	{"weather rain", "Set the weather to rain"},
	{"weather rain ", "Incorrect argument for command...ather rain <--[HERE]"},
	{"weather rain  ", "Expected float...ther rain  <--[HERE]"},
	{"weather rain 1", "Set the weather to rain"},
	{"weather rain 0", "The tick count must not be less than 1: found 0...her rain 0<--[HERE]"},
	{"weather rain -1", "The tick count must not be less than 1: found -1...er rain -1<--[HERE]"},
	{"weather rain 0.4", "The tick count must not be less than 1: found 0...r rain 0.4<--[HERE]"},
	{"weather rain .5", "Set the weather to rain"},
	{"weather rain 1.4", "Set the weather to rain"},
	{"weather rain 1.5", "Set the weather to rain"},
	{"weather rain 1.51", "Set the weather to rain"},
	{"weather rain 1t", "Set the weather to rain"},
	{"weather rain 1s", "Set the weather to rain"},
	{"weather rain 1d", "Set the weather to rain"},
	{"weather rain 0.05s", "Set the weather to rain"},
	{"weather rain .01d", "Set the weather to rain"},
	{"weather rain 2m", "Invalid unit...er rain 2m<--[HERE]"},
	{"weather rain 2147483647", "Set the weather to rain"},
	{"weather rain 1000001", "Set the weather to rain"},
	{"weather rain 1e6", "Invalid unit...r rain 1e6<--[HERE]"},
	{"weather rain 4x", "Invalid unit...er rain 4x<--[HERE]"},
	{"weather rain 1.2.3s", "Invalid float '1.2.3'...ther rain 1.2.3s<--[HERE]"},
	{"weather rain 1s x", "Incorrect argument for command...r rain 1s x<--[HERE]"},
	{"weather rain +1", "Expected float...ther rain +1<--[HERE]"},
	{"weather rain foo", "Expected float...ther rain foo<--[HERE]"},
	{"weather rain 2 ", "Incorrect argument for command...her rain 2 <--[HERE]"},
	{"weather rain 2  ", "Incorrect argument for command...er rain 2  <--[HERE]"},
	{"weather rain 1t\t", "Expected whitespace to end one argument, but found trailing data...er rain 1t\t<--[HERE]"},
	{"weather clear", "Set the weather to clear"},
	{"weather clear ", "Incorrect argument for command...ther clear <--[HERE]"},
	{"weather clear  ", "Expected float...her clear  <--[HERE]"},
	{"weather clear 1", "Set the weather to clear"},
	{"weather clear 0", "The tick count must not be less than 1: found 0...er clear 0<--[HERE]"},
	{"weather clear -1", "The tick count must not be less than 1: found -1...r clear -1<--[HERE]"},
	{"weather clear 0.4", "The tick count must not be less than 1: found 0... clear 0.4<--[HERE]"},
	{"weather clear .5", "Set the weather to clear"},
	{"weather clear 1.4", "Set the weather to clear"},
	{"weather clear 1.5", "Set the weather to clear"},
	{"weather clear 1.51", "Set the weather to clear"},
	{"weather clear 1t", "Set the weather to clear"},
	{"weather clear 1s", "Set the weather to clear"},
	{"weather clear 1d", "Set the weather to clear"},
	{"weather clear 0.05s", "Set the weather to clear"},
	{"weather clear .01d", "Set the weather to clear"},
	{"weather clear 2m", "Invalid unit...r clear 2m<--[HERE]"},
	{"weather clear 2147483647", "Set the weather to clear"},
	{"weather clear 1000001", "Set the weather to clear"},
	{"weather clear 1e6", "Invalid unit... clear 1e6<--[HERE]"},
	{"weather clear 4x", "Invalid unit...r clear 4x<--[HERE]"},
	{"weather clear 1.2.3s", "Invalid float '1.2.3'...her clear 1.2.3s<--[HERE]"},
	{"weather clear 1s x", "Incorrect argument for command... clear 1s x<--[HERE]"},
	{"weather clear +1", "Expected float...her clear +1<--[HERE]"},
	{"weather clear foo", "Expected float...her clear foo<--[HERE]"},
	{"weather clear 2 ", "Incorrect argument for command...er clear 2 <--[HERE]"},
	{"weather clear 2  ", "Incorrect argument for command...r clear 2  <--[HERE]"},
	{"weather clear 1t\t", "Expected whitespace to end one argument, but found trailing data...r clear 1t\t<--[HERE]"},
	{"weather thunder", "Set the weather to rain & thunder"},
	{"weather thunder ", "Incorrect argument for command...er thunder <--[HERE]"},
	{"weather thunder  ", "Expected float...r thunder  <--[HERE]"},
	{"weather thunder 1", "Set the weather to rain & thunder"},
	{"weather thunder 0", "The tick count must not be less than 1: found 0... thunder 0<--[HERE]"},
	{"weather thunder -1", "The tick count must not be less than 1: found -1...thunder -1<--[HERE]"},
	{"weather thunder 0.4", "The tick count must not be less than 1: found 0...hunder 0.4<--[HERE]"},
	{"weather thunder .5", "Set the weather to rain & thunder"},
	{"weather thunder 1.4", "Set the weather to rain & thunder"},
	{"weather thunder 1.5", "Set the weather to rain & thunder"},
	{"weather thunder 1.51", "Set the weather to rain & thunder"},
	{"weather thunder 1t", "Set the weather to rain & thunder"},
	{"weather thunder 1s", "Set the weather to rain & thunder"},
	{"weather thunder 1d", "Set the weather to rain & thunder"},
	{"weather thunder 0.05s", "Set the weather to rain & thunder"},
	{"weather thunder .01d", "Set the weather to rain & thunder"},
	{"weather thunder 2m", "Invalid unit...thunder 2m<--[HERE]"},
	{"weather thunder 2147483647", "Set the weather to rain & thunder"},
	{"weather thunder 1000001", "Set the weather to rain & thunder"},
	{"weather thunder 1e6", "Invalid unit...hunder 1e6<--[HERE]"},
	{"weather thunder 4x", "Invalid unit...thunder 4x<--[HERE]"},
	{"weather thunder 1.2.3s", "Invalid float '1.2.3'...r thunder 1.2.3s<--[HERE]"},
	{"weather thunder 1s x", "Incorrect argument for command...hunder 1s x<--[HERE]"},
	{"weather thunder +1", "Expected float...r thunder +1<--[HERE]"},
	{"weather thunder foo", "Expected float...r thunder foo<--[HERE]"},
	{"weather thunder 2 ", "Incorrect argument for command... thunder 2 <--[HERE]"},
	{"weather thunder 2  ", "Incorrect argument for command...thunder 2  <--[HERE]"},
	{"weather thunder 1t\t", "Expected whitespace to end one argument, but found trailing data...thunder 1t\t<--[HERE]"},
	{"scoreboard objectives add Audit dummy", "Created new objective [Audit]"},
	{"scoreboard players set Day Audit -23", "Set [Audit] for Day to -23"},
	{"execute store result score Day Audit run weather rain", "Set the weather to rain"},
	{"scoreboard players get Day Audit", "Day has -1 [Audit]"},
	{"scoreboard players set Day Audit -23", "Set [Audit] for Day to -23"},
	{"execute store result score Day Audit run weather rain 1", "Set the weather to rain"},
	{"scoreboard players get Day Audit", "Day has 1 [Audit]"},
	{"scoreboard players set Day Audit -23", "Set [Audit] for Day to -23"},
	{"execute store result score Day Audit run weather clear 3", "Set the weather to clear"},
	{"scoreboard players get Day Audit", "Day has 3 [Audit]"},
	{"scoreboard players set Day Audit -23", "Set [Audit] for Day to -23"},
	{"execute store result score Day Audit run weather thunder 0.5s", "Set the weather to rain & thunder"},
	{"scoreboard players get Day Audit", "Day has 10 [Audit]"},
	{"scoreboard players set Day Audit -23", "Set [Audit] for Day to -23"},
	{"execute store result score Day Audit run weather thunder 1d", "Set the weather to rain & thunder"},
	{"scoreboard players get Day Audit", "Day has 24000 [Audit]"},
	{"scoreboard players set Day Audit -23", "Set [Audit] for Day to -23"},
	{"execute store result score Day Audit run weather clear 0", "The tick count must not be less than 1: found 0...er clear 0<--[HERE]"},
	{"scoreboard players get Day Audit", "Day has -23 [Audit]"},
	{"scoreboard players set Day Audit -23", "Set [Audit] for Day to -23"},
	{"execute store result score Day Audit run weather clear 2m", "Invalid unit...r clear 2m<--[HERE]"},
	{"scoreboard players get Day Audit", "Day has -23 [Audit]"},
	{"scoreboard players set Day Audit -23", "Set [Audit] for Day to -23"},
	{"execute store result score Day Audit run weather clear 12t", "Set the weather to clear"},
	{"scoreboard players get Day Audit", "Day has 12 [Audit]"},
	{"scoreboard players set Day Audit -23", "Set [Audit] for Day to -23"},
	{"execute store result score Day Audit run weather rain -1s", "The tick count must not be less than 1: found -20...r rain -1s<--[HERE]"},
	{"scoreboard players get Day Audit", "Day has -23 [Audit]"},
}

func TestWeatherCommandGrammarParity(t *testing.T) {
	checkPlayerCommandRows(t, "", 117, "ccbbae305a45824e3ee97e239849f632a610f9957f33308a077c445a37ddefed", func(d *combatClock) []string {
		var inputs []string
		for _, tc := range weatherCommandCases {
			// Player chat rejects literal tabs before parsing the command.
			if !strings.ContainsRune(tc.command, '\t') {
				inputs = append(inputs, tc.command)
			}
		}
		return inputs
	})
}

func TestDedicatedWeatherCountersParity(t *testing.T) {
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
			for _, tc := range weatherCommandCases {
				check(tc.command, tc.want)
			}
			save := func(arg, want string) weatherSaveProbeState {
				t.Helper()
				check("weather "+arg, want)
				check("save-all flush", "Saving the game (this may take a moment!)Saved the game")
				state := recordWeatherSaveProbe(t, arg, filepath.Join(dir, "world"))
				if got := now(); got != before {
					t.Fatalf("game time moved from %d to %d", before, got)
				}
				return state
			}
			// A parse failure must leave all five fields from the last valid
			// command in the next save, even for a very large valid duration.
			for _, tc := range []struct {
				arg, reply string
				want       weatherSaveProbeState
			}{
				{"clear 1", "Set the weather to clear", weatherSaveProbeState{1, 0, 0, 0, 0}},
				{"rain 2", "Set the weather to rain", weatherSaveProbeState{0, 2, 2, 1, 0}},
				{"thunder 6", "Set the weather to rain & thunder", weatherSaveProbeState{0, 6, 6, 1, 1}},
				{"clear 0.5", "Set the weather to clear", weatherSaveProbeState{1, 0, 0, 0, 0}},
				{"rain .01d", "Set the weather to rain", weatherSaveProbeState{0, 240, 240, 1, 0}},
				{"rain .05s", "Set the weather to rain", weatherSaveProbeState{0, 1, 1, 1, 0}},
				{"clear 0.04s", "Set the weather to clear", weatherSaveProbeState{1, 0, 0, 0, 0}},
				{"thunder 2d", "Set the weather to rain & thunder", weatherSaveProbeState{0, 48000, 48000, 1, 1}},
				{"clear 1s", "Set the weather to clear", weatherSaveProbeState{20, 0, 0, 0, 0}},
				{"rain 1m", "Invalid unit...er rain 1m<--[HERE]", weatherSaveProbeState{20, 0, 0, 0, 0}},
				{"rain 2147483647", "Set the weather to rain", weatherSaveProbeState{0, 2147483647, 2147483647, 1, 0}},
				{"thunder 1000001", "Set the weather to rain & thunder", weatherSaveProbeState{0, 1000001, 1000001, 1, 1}},
				{"clear 1e6", "Invalid unit... clear 1e6<--[HERE]", weatherSaveProbeState{0, 1000001, 1000001, 1, 1}},
				{"thunder 0", "The tick count must not be less than 1: found 0... thunder 0<--[HERE]", weatherSaveProbeState{0, 1000001, 1000001, 1, 1}},
				{"rain -1", "The tick count must not be less than 1: found -1...er rain -1<--[HERE]", weatherSaveProbeState{0, 1000001, 1000001, 1, 1}},
			} {
				if got := save(tc.arg, tc.reply); got != tc.want {
					t.Errorf("weather %s saved %+v want %+v", tc.arg, got, tc.want)
				}
			}
			// The server chooses a new duration when the argument is absent.
			// Match the inclusive range and require synchronized timers for storms.
			for range 3 {
				a := save("clear", "Set the weather to clear")
				if a.clear < 12000 || a.clear > 180000 || a != (weatherSaveProbeState{clear: a.clear}) {
					t.Fatal("clear", a)
				}
				b := save("rain", "Set the weather to rain")
				if b.rain < 12000 || b.rain > 24000 || b != (weatherSaveProbeState{rain: b.rain, thunder: b.rain, raining: 1}) {
					t.Fatal("rain", b)
				}
				c := save("thunder", "Set the weather to rain & thunder")
				if c.rain < 3600 || c.rain > 15600 || c != (weatherSaveProbeState{rain: c.rain, thunder: c.rain, raining: 1, thundering: 1}) {
					t.Fatal("thunder", c)
				}
			}
		})
	}
}
