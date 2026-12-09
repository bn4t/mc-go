//go:build blackbox

package blackbox

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestDedicatedBanSourceParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, name := range []string{"vanilla", "mc-go"} {
		t.Run(name, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			props := dedicatedConsoleProperties(rconPort, false)
			var addr, logPath string
			var send func(string)
			var wait func() int
			if name == "vanilla" {
				addr, send, wait = vanillaConsole(t, jar, port, props, nil, dir)
				logPath = filepath.Join(dir, "vanilla.log")
			} else {
				writeVanillaServerDir(t, dir, port, props, nil)
				process := startDedicatedConsole(t, dir, port)
				addr, logPath, wait = process.addr, process.logPath, process.wait
				send = func(command string) {
					if _, err := io.WriteString(process.input, command+"\n"); err != nil {
						t.Fatal(err)
					}
				}
			}
			const issuer = "BanIssuer"
			actor, state := capacityLogin(t, addr, issuer, "ban source executor")
			if state != "Play" {
				t.Fatalf("issuer entered %s, want Play", state)
			}
			defer actor.conn.Close()
			control := dedicatedConsoleRCON(t, rconPort)
			defer control.Close()
			for idx, tc := range []struct {
				prefix, verb, target, source string
				remote                       bool
			}{
				{"", "ban-ip", "192.0.2.31", "Server", false},
				{"", "ban", "consoletarget", "Server", false},
				{"", "ban-ip", "192.0.2.32", "Rcon", true},
				{"", "ban", "rcontarget", "Rcon", true},
				{"execute as " + issuer + " run ", "ban-ip", "192.0.2.33", issuer, false},
				{"execute as " + issuer + " run ", "ban", "executetarget", issuer, false},
				{"execute at " + issuer + " run ", "ban-ip", "192.0.2.34", "Server", false},
			} {
				command := tc.prefix + tc.verb + " " + tc.target + " parity"
				file, reply := "banned-players.json", "Banned "
				if tc.verb == "ban-ip" {
					file, reply = "banned-ips.json", "Banned IP "
				}
				reply += tc.target + ": parity"
				if tc.remote {
					checkRCONIPv4Reply(t, control, int32(81+idx), command, reply)
				} else {
					send(command)
					waitDedicatedConsoleLine(t, logPath, reply)
				}
				checkDedicatedBanSource(t, dir, file, tc.target, tc.source)
			}
			send("stop")
			if code := wait(); code != 0 {
				t.Fatalf("console stop exited with code %d", code)
			}
		})
	}
}

func checkDedicatedBanSource(t *testing.T, dir, file, target, want string) {
	t.Helper()
	var rows []struct {
		IP, Name, Reason, Source string
	}
	raw, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("decode %s: %v", file, err)
	}
	for _, row := range rows {
		if row.IP == target || row.Name == target {
			t.Logf("%s entry %s has source %q", file, target, row.Source)
			if row.Source != want || row.Reason != "parity" {
				t.Errorf("%s entry %s has source %q and reason %q, want %q and parity", file, target, row.Source, row.Reason, want)
			}
			return
		}
	}
	t.Fatalf("%s entry missing for %s: %s", file, target, raw)
}
