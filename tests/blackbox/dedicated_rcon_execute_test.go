//go:build blackbox

package blackbox

import (
	"strings"
	"testing"
)

func TestDedicatedRCONExecuteSourceParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			props := dedicatedConsoleProperties(rconPort, false)
			var addr string
			var wait func() int
			if target == "vanilla" {
				addr, _, wait = vanillaConsole(t, jar, port, props, nil, dir)
			} else {
				writeVanillaServerDir(t, dir, port, props, nil)
				process := startDedicatedConsole(t, dir, port)
				addr, wait = process.addr, process.wait
			}
			control := dedicatedConsoleRCON(t, rconPort)
			rconSend(t, control, 79, 2, "setworldspawn 96 -60 96 0 0")
			if id, typ, body := rconPkt(t, control); id != 79 || typ != 0 || !strings.HasPrefix(body, "Set the world spawn point to 96, -60, 96 ") {
				t.Fatalf("setworldspawn reply id=%d type=%d text=%q", id, typ, body)
			}
			guest := openChatTestPeer(t, addr, "ExecuteGuest")
			other := openChatTestPeer(t, addr, "ExecuteOther")
			defer guest.Close()
			defer other.Close()
			movingBorderReply(t, capturePlayCommand(t, guest, "datapack list enabled"), "command.unknown.command")
			checkRCONIPv4Reply(t, control, 80, "setblock 96 -61 96 minecraft:gold_block", "Changed the block at 96, -61, 96")
			checkRCONIPv4Reply(t, control, 81, "scoreboard objectives add remote_exec dummy", "Created new objective [remote_exec]")
			const list = "There are 1 data pack(s) enabled: [vanilla (built-in)]"
			for i, tc := range []struct{ command, want string }{
				{"execute run execute run datapack list enabled", list},
				{"execute store result score packs remote_exec run datapack list enabled", list},
				{"execute if score packs remote_exec matches 1", "Test passed"},
				{"execute if entity @s", "Test failed"},
				{"execute if block ~ ~-1 ~ minecraft:gold_block", "Test passed"},
				{"execute as ExecuteGuest if entity @s[name=ExecuteGuest] if block ~ ~-1 ~ minecraft:gold_block run datapack list enabled", list},
				{"execute as @a run datapack list enabled", list + list},
			} {
				request := int32(82 + i)
				rconSend(t, control, request, 2, tc.command)
				id, typ, body := rconPkt(t, control)
				t.Logf("RCON %q reply id=%d type=%d text=%q", tc.command, id, typ, body)
				if id != request || typ != 0 || body != tc.want {
					t.Errorf("RCON %q reply id=%d type=%d text=%q, want %q", tc.command, id, typ, body, tc.want)
				}
			}
			checkRCONIPv4Reply(t, control, 89, "stop", "Stopping the server")
			if code := wait(); code != 0 {
				t.Fatalf("RCON stop exited with code %d", code)
			}
		})
	}
}
