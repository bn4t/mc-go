//go:build blackbox

package blackbox

import (
	"io"
	"testing"
	"time"
)

func TestDedicatedActiveStepStopParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, name := range []string{"vanilla", "mc-go"} {
		t.Run(name, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			props := dedicatedConsoleProperties(rconPort, false)
			props["pause-when-empty-seconds"] = "0"
			var addr string
			var send func(string)
			var wait func() int
			if name == "vanilla" {
				addr, send, wait = vanillaConsole(t, jar, port, props, nil, dir)
			} else {
				writeVanillaServerDir(t, dir, port, props, nil)
				process := startDedicatedConsole(t, dir, port)
				addr, wait = process.addr, process.wait
				send = func(line string) {
					if _, err := io.WriteString(process.input, line+"\n"); err != nil {
						t.Fatal(err)
					}
				}
			}
			actor, state := capacityLogin(t, addr, "StepObserver", "admit a player before stepping")
			if state != "Play" {
				t.Fatalf("player reached %s, want Play", state)
			}
			defer actor.conn.Close()
			checkReentryStatus(t, addr, "observer admitted before stepping", offlineStatusSample("StepObserver"))
			control := dedicatedConsoleRCON(t, rconPort)
			defer control.Close()
			checkRCONIPv4Reply(t, control, 80, "tick freeze", "The game is frozen")
			checkRCONIPv4Reply(t, control, 81, "tick rate 1", "Set the target tick rate to 1.0 per second")
			gameTime := dedicatedPauseGameTime(t, control)
			before := gameTime()
			checkRCONIPv4Reply(t, control, 82, "tick step 64", "Stepping 64 tick(s)")
			deadline := time.Now().Add(5 * time.Second)
			observed := before
			for time.Now().Before(deadline) {
				if observed = gameTime(); observed > before {
					break
				}
				time.Sleep(15 * time.Millisecond)
			}
			if observed != before+1 {
				t.Fatalf("first observed step advanced from %d to %d, want one tick", before, observed)
			}
			checkRCONIPv4Reply(t, control, 83, "tick step stop", "Interrupted the current tick step")
			stopped := gameTime()
			if stopped < observed || stopped > observed+1 {
				t.Fatalf("stop after observing tick %d left the clock at %d, want no more than one extra tick", observed, stopped)
			}
			time.Sleep(1250 * time.Millisecond)
			if later := gameTime(); later != stopped {
				t.Fatalf("clock moved from %d to %d after step stop", stopped, later)
			}
			checkRCONIPv4Reply(t, control, 84, "tick step stop", "No tick step in progress")
			t.Logf("observed one step and canceled the rest after %d total ticks", stopped-before)
			send("stop")
			if code := wait(); code != 0 {
				t.Fatalf("console stop exited with code %d", code)
			}
		})
	}
}
