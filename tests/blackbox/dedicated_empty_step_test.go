//go:build blackbox

package blackbox

import (
	"io"
	"testing"
	"time"

	"mc-go/internal/server"
)

func TestDedicatedEmptyStepParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, name := range []string{"vanilla", "mc-go"} {
		t.Run(name, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			props := dedicatedConsoleProperties(rconPort, false)
			props["pause-when-empty-seconds"] = "1"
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
			control := dedicatedConsoleRCON(t, rconPort)
			defer control.Close()
			initial := waitDedicatedLevelSave(t, dir, 19, "easy")
			gameTime := dedicatedPauseGameTime(t, control)
			checkRCONIPv4Reply(t, control, 80, "tick freeze", "The game is frozen")
			checkRCONIPv4Reply(t, control, 81, "tick step 3", "Stepping 3 tick(s)")
			time.Sleep(250 * time.Millisecond)
			if got := gameTime(); got != initial {
				t.Errorf("game time after step while empty = %d, want %d", got, initial)
			}
			checkRCONIPv4Reply(t, control, 82, "tick step stop", "Interrupted the current tick step")
			checkRCONIPv4Reply(t, control, 83, "tick step stop", "No tick step in progress")
			checkRCONIPv4Reply(t, control, 84, "tick step 5", "Stepping 5 tick(s)")
			actor := withholdInitialConfigurationFinish(t, addr, "StepGuest")
			defer actor.conn.Close()
			time.Sleep(300 * time.Millisecond)
			if got := gameTime(); got != initial {
				t.Fatalf("game time during held Configuration = %d, want %d", got, initial)
			}
			appearanceWrite(t, actor, server.IDConfigFinishAck, nil)
			if readCapacityPlay(t, actor, "admit a player to release queued steps") == 0 {
				t.Fatal("player disconnected before entering Play")
			}
			want := initial + 5
			deadline := time.Now().Add(6 * time.Second)
			for time.Now().Before(deadline) && gameTime() < want {
				time.Sleep(30 * time.Millisecond)
			}
			time.Sleep(300 * time.Millisecond)
			if got := gameTime(); got != want {
				t.Fatalf("game time after the admitted player released the steps = %d, want %d", got, want)
			}
			checkRCONIPv4Reply(t, control, 85, "tick step stop", "No tick step in progress")
			t.Logf("canceled 3 ticks at %d and ran the queued 5 ticks on admission", initial)
			send("stop")
			if code := wait(); code != 0 {
				t.Fatalf("console stop exited with code %d", code)
			}
		})
	}
}
