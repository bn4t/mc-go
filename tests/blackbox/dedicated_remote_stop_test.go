//go:build blackbox

package blackbox

import "testing"

func TestDedicatedRCONStopSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, name := range []string{"vanilla", "mc-go"} {
		t.Run(name, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			props := dedicatedConsoleProperties(rconPort, false)
			props["pause-when-empty-seconds"] = "0"
			var wait func() int
			if name == "vanilla" {
				_, _, wait = vanillaConsole(t, jar, port, props, nil, dir)
			} else {
				writeVanillaServerDir(t, dir, port, props, nil)
				wait = startDedicatedConsole(t, dir, port).wait
			}
			control := dedicatedConsoleRCON(t, rconPort)
			defer control.Close()
			checkRCONIPv4Reply(t, control, 80, "difficulty", "The difficulty is Easy")
			checkRCONIPv4Reply(t, control, 81, "difficulty hard", "The difficulty has been set to Hard")
			checkRCONIPv4Reply(t, control, 82, "stop", "Stopping the server")
			if code := wait(); code != 0 {
				t.Fatalf("RCON stop exited with code %d", code)
			}
			checkDedicatedSavedDifficulty(t, dir)
		})
	}
}
