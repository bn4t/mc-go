//go:build blackbox

package blackbox

import "testing"

func TestDedicatedRCONExperienceParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, name := range []string{"vanilla", "mc-go"} {
		t.Run(name, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			props := dedicatedConsoleProperties(rconPort, false)
			var addr string
			var wait func() int
			if name == "vanilla" {
				addr, _, wait = vanillaConsole(t, jar, port, props, nil, dir)
			} else {
				writeVanillaServerDir(t, dir, port, props, nil)
				process := startDedicatedConsole(t, dir, port)
				addr, wait = process.addr, process.wait
			}
			control := dedicatedConsoleRCON(t, rconPort)
			defer control.Close()
			login := func(profile string) {
				t.Helper()
				peer, state := capacityLogin(t, addr, profile, "experience target")
				if state != "Play" {
					t.Fatalf("%s reached %s, want Play", profile, state)
				}
				newChatSinkTP(peer.pr, peer.pw)
			}
			login("XPGuest")
			checkRCONIPv4Reply(t, control, 81, "experience set XPGuest 9 levels", "Set 9 experience levels on XPGuest")
			checkRCONIPv4Reply(t, control, 82, "experience query @p levels", "XPGuest has 9 experience levels")
			login("RCON")
			checkRCONIPv4Reply(t, control, 83, "experience query @s levels", "No player was found")
			checkRCONIPv4Reply(t, control, 84, "xp add @a 2 levels", "Gave 2 experience levels to 2 players")
			checkRCONIPv4Reply(t, control, 85, "xp query RCON levels", "RCON has 2 experience levels")
			checkRCONIPv4Reply(t, control, 86, "experience query XPGuest levels", "XPGuest has 11 experience levels")
			checkRCONIPv4Reply(t, control, 87, "stop", "Stopping the server")
			if code := wait(); code != 0 {
				t.Fatalf("RCON stop exited with code %d", code)
			}
		})
	}
}
