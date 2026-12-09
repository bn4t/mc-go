//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestNativeAdvancementRequirementsParity(t *testing.T) {
	const player = "AdvRequirements"
	const path = "world/datapacks/advrestore/"
	const obtained = "2026-12-01 12:34:56 +0000"
	const advancement = `{"criteria":{"a":{"trigger":"minecraft:impossible"},"b":{"trigger":"minecraft:impossible"},"c":{"trigger":"minecraft:impossible"}},"requirements":[["a","b"],["c"]]}`
	file := filepath.Join("world", "players", "advancements", server.DashUUID(server.OfflineUUID(player))+".json")
	progress := fmt.Sprintf(`{
		"advrestore:complete":{"criteria":{"a":%[1]q,"c":%[1]q,"obsolete":%[1]q},"done":false},
		"advrestore:partial":{"criteria":{"b":%[1]q,"obsolete":%[1]q},"done":true},
		"advrestore:obsolete":{"criteria":{"obsolete":%[1]q},"done":true},
		"advrestore:removed":{"criteria":{"a":%[1]q,"c":%[1]q},"done":true},
		"DataVersion":%[2]d
	}`, obtained, world.DataVersion26_2)
	files := map[string]string{
		"ops.json":           opsJSONFor(player),
		file:                 progress,
		path + "pack.mcmeta": `{"pack":{"description":"advancement restore fixture","min_format":107,"max_format":107}}`,
		path + "data/advrestore/advancement/complete.json": advancement,
		path + "data/advrestore/advancement/partial.json":  advancement,
		path + "data/advrestore/advancement/obsolete.json": advancement,
	}
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			props := dedicatedConsoleProperties(rconPort, false)
			props["command-spam-threshold-seconds"] = "0"
			var addr string
			var wait func() int
			if target == "vanilla" {
				addr, _, wait = vanillaConsole(t, jar, port, props, files, dir)
			} else {
				writeVanillaServerDir(t, dir, port, props, files)
				process := startDedicatedConsole(t, dir, port)
				addr, wait = process.addr, process.wait
			}
			peer := openChatTestPeer(t, addr, player)
			for _, query := range []struct {
				progress string
				match    bool
			}{
				{"advrestore:complete=true", true},
				{"advrestore:partial=true", false},
				{"advrestore:partial={b=true,c=false}", true},
				{"advrestore:obsolete=true", false},
				{"advrestore:obsolete=false", true},
			} {
				command := "execute if entity @s[advancements={" + query.progress + "}]"
				want := "commands.execute.conditional.fail"
				if query.match {
					want = "commands.execute.conditional.pass_count"
				}
				var got string
				for _, packet := range capturePlayCommand(t, peer, command) {
					if packet.ID == server.IDPlaySystemChatCB {
						if key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", packet.ID, packet.Data)); ok {
							got = key
						}
					}
				}
				if got != want {
					t.Errorf("%s reply = %q, want %q", command, got, want)
				}
				t.Logf("%s reply %s", command, got)
			}
			savedPath := filepath.Join(dir, file)
			if got, err := os.ReadFile(savedPath); err != nil || !bytes.Equal(got, []byte(progress)) {
				t.Errorf("login changed the input advancement file, read error %v", err)
			}
			control := dedicatedConsoleRCON(t, rconPort)
			checkRCONIPv4Reply(t, control, 81, "stop", "Stopping the server")
			if code := wait(); code != 0 {
				t.Fatalf("RCON stop exited with code %d", code)
			}
			checkNativeAdvancementRequirementsFile(t, savedPath, obtained)
		})
	}
}

func checkNativeAdvancementRequirementsFile(t *testing.T, path, timestamp string) {
	t.Helper()
	const layout = "2006-01-02 15:04:05 -0700"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]json.RawMessage
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		name string
		done bool
		want map[string]string
	}{
		{"complete", true, map[string]string{"a": timestamp, "c": timestamp}},
		{"partial", false, map[string]string{"b": timestamp}},
	} {
		var entry struct {
			Done     bool
			Criteria map[string]string
		}
		id := "advrestore:" + check.name
		err := json.Unmarshal(saved[id], &entry)
		for criterion, value := range entry.Criteria {
			if at, err := time.Parse(layout, value); err == nil {
				entry.Criteria[criterion] = at.UTC().Format(layout)
			}
		}
		if err != nil || entry.Done != check.done || !maps.Equal(entry.Criteria, check.want) {
			t.Errorf("saved progress for %s = %s, want done=%t criteria=%v", id, saved[id], check.done, check.want)
		}
		t.Logf("saved %s progress %s", id, saved[id])
	}
	for _, id := range []string{"advrestore:obsolete", "advrestore:removed"} {
		if body, present := saved[id]; present {
			t.Errorf("saved irrelevant progress for %s: %s", id, body)
		}
	}
}
