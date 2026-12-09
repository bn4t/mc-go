//go:build blackbox

package blackbox

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestDedicatedEmptyAdminListsParity(t *testing.T) {
	jar := blackboxJar(t)
	files := []string{"ops.json", "whitelist.json", "banned-players.json", "banned-ips.json"}
	properties := map[string]string{"server-ip": "127.0.0.1", "view-distance": "2", "simulation-distance": "2"}
	for _, name := range []string{"vanilla", "mc-go", "legacy-null-handoff"} {
		t.Run(name, func(t *testing.T) {
			port, ok := freePort()
			if !ok {
				t.Skip("loopback binds blocked in this environment")
			}
			dir := t.TempDir()
			var initialFiles map[string]string
			if name == "legacy-null-handoff" {
				initialFiles = make(map[string]string, len(files))
				for _, file := range files {
					initialFiles[file] = "null"
				}
			}
			writeVanillaServerDir(t, dir, port, properties, initialFiles)
			var send func(string)
			var wait func() int
			var logPath string
			if name == "vanilla" {
				_, send, wait = vanillaConsoleExisting(t, jar, port, dir)
				logPath = filepath.Join(dir, "vanilla.log")
			} else {
				process := startDedicatedConsole(t, dir, port)
				wait, logPath = process.wait, process.logPath
				send = func(line string) {
					if _, err := io.WriteString(process.input, line+"\n"); err != nil {
						t.Fatal(err)
					}
				}
			}
			read := func(name string) []byte {
				data, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			for _, file := range files {
				if got := string(read(file)); got != "[]" {
					t.Errorf("startup %s contains %q, want []", file, got)
				}
			}
			const ip, banFile = "192.0.2.42", "banned-ips.json"
			send("ban-ip " + ip + " parity")
			waitDedicatedConsoleLine(t, logPath, "Banned IP "+ip+": parity")
			var bans []struct{ IP, Reason string }
			if err := json.Unmarshal(read(banFile), &bans); err != nil || len(bans) != 1 || bans[0].IP != ip || bans[0].Reason != "parity" {
				t.Fatalf("ban list after ban-ip = %+v, decode error=%v", bans, err)
			}
			send("pardon-ip " + ip)
			waitDedicatedConsoleLine(t, logPath, "Unbanned IP "+ip)
			if got := string(read(banFile)); got != "[]" {
				t.Errorf("%s after the last pardon contains %q, want []", banFile, got)
			}
			send("stop")
			if code := wait(); code != 0 {
				t.Fatalf("console stop exited with code %d", code)
			}
			if name == "legacy-null-handoff" {
				_, send, wait := vanillaConsoleExisting(t, jar, port, dir)
				t.Log("vanilla served Status after opening the converted admin files")
				send("stop")
				if code := wait(); code != 0 {
					t.Fatalf("vanilla stop exited with code %d", code)
				}
			}
		})
	}
}
