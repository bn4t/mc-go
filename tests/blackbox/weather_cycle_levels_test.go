//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// Capture the complete Game Event payloads between acknowledged clock
// boundaries, including repeated levels when visible rain starts or ends.
func TestWeatherCycleLevelsParity(t *testing.T) {
	var official []string
	runHiveClock(t, "RainWalk", func(d *combatClock) {
		t := d.t
		d.extra = append(d.extra, server.IDPlayGameEvent)
		var events, rows []string
		d.observe = func(p conformance.Packet) {
			if p.ID != server.IDPlayGameEvent {
				return
			}
			if len(p.Data) != 5 {
				t.Fatalf("malformed Game Event %x", p.Data)
			}
			switch p.Data[0] {
			case 1, 2, 7, 8:
				events = append(events, fmt.Sprintf("%x", p.Data))
			}
		}
		d.age = d.now()
		start := d.age
		checkpoint := func(stage string, n int64) {
			t.Helper()
			if n > 0 {
				d.advance(n)
			}
			if got := d.now(); got != d.age {
				t.Fatalf("age at %s: %d want %d", stage, got, d.age)
			}
			row := fmt.Sprintf("%03d %s %v", d.age-start, stage, events)
			if official != nil && (len(rows) >= len(official) || row != official[len(rows)]) {
				t.Fatalf("weather packet mismatch at %s, row %d: %s", stage, len(rows), row)
			}
			rows = append(rows, row)
			events = nil
		}
		for _, mode := range []string{"rain", "thunder", "clear"} {
			d.command("gamerule advance_weather false", "commands.gamerule.set")
			d.command("weather "+mode+" 3t", "commands.weather.set."+mode)
			checkpoint(mode+"-set", 0)
			checkpoint(mode+"-held", 22)
			d.command("gamerule advance_weather true", "commands.gamerule.set")
			for i := 1; i <= 5; i++ {
				checkpoint(fmt.Sprintf("%s-%d", mode, i), 1)
			}
			checkpoint(mode+"-tail", 22)
			d.command("weather clear 100t", "commands.weather.set.clear")
			checkpoint(mode+"-cleared", 35)
		}
		checkHiveRows(t, "Weather cycle levels", rows, "654ed21d98d995757df9e5de04f84ef9f6c922193aadd48655256531ba6c3113")
		official = rows
	})
}
