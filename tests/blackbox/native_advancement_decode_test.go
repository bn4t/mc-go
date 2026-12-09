//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestNativeAdvancementDecodeParity(t *testing.T) {
	const pack = "world/datapacks/advdamage/"
	const definition = `{"criteria":{"earned":{"trigger":"minecraft:impossible"}}}`
	const valid = `{"criteria":{"earned":"2026-12-01 12:34:56 +0000"}}`
	validProgress := func(other string) string {
		return fmt.Sprintf(`{"advdamage:control":%s,%s,"DataVersion":%d}`, valid, other, world.DataVersion26_2)
	}
	cases := []struct {
		profile, raw string
		shouldLoad   bool
	}{
		{"GoodAdvFile", validProgress(`"advdamage:second":` + valid), true},
		{"BadAdvDate", validProgress(`"advdamage:second":{"criteria":{"earned":"invalid date"}}`), false},
		{"BadAdvShape", validProgress(`"advdamage:second":{"criteria":{"earned":{}}}`), false},
		{"BadAdvFlag", validProgress(`"advdamage:second":{"criteria":{"earned":"2026-12-01 12:34:56 +0000"},"done":"true"}`), false},
		{"BadAdvResource", validProgress(`"invalid id":` + valid), false},
		{"BadAdvAlias", validProgress(`"decode_extra":` + valid + `,"minecraft:decode_extra":` + valid), false},
		{"BadAdvJSON", `{"advdamage:control":` + valid + `,"DataVersion":`, false},
	}
	files := map[string]string{
		pack + "pack.mcmeta":                             `{"pack":{"description":"advancement decode fixture","min_format":107,"max_format":107}}`,
		pack + "data/advdamage/advancement/control.json": definition,
		pack + "data/advdamage/advancement/second.json":  definition,
	}
	profiles := make([]string, 0, len(cases))
	for _, tc := range cases {
		profiles = append(profiles, tc.profile)
		files[nativeAdvancementDecodePath(tc.profile)] = tc.raw
	}
	files["ops.json"] = opsJSONFor(profiles...)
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
			for _, tc := range cases {
				t.Run(tc.profile, func(t *testing.T) {
					peer := openChatTestPeer(t, addr, tc.profile)
					defer peer.Close()
					want := "commands.execute.conditional.fail"
					if tc.shouldLoad {
						want = "commands.execute.conditional.pass_count"
					}
					for _, id := range []string{"advdamage:control", "advdamage:second"} {
						command := "execute if entity @s[advancements={" + id + "=true}]"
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
						t.Logf("%s reply %s", id, got)
					}
					got, err := os.ReadFile(filepath.Join(dir, nativeAdvancementDecodePath(tc.profile)))
					if err != nil || !bytes.Equal(got, []byte(tc.raw)) {
						t.Errorf("login changed the input advancement file, read error %v", err)
					}
				})
			}
			control := dedicatedConsoleRCON(t, rconPort)
			checkRCONIPv4Reply(t, control, 81, "stop", "Stopping the server")
			if code := wait(); code != 0 {
				t.Fatalf("RCON stop exited with code %d", code)
			}
			for _, tc := range cases {
				raw, err := os.ReadFile(filepath.Join(dir, nativeAdvancementDecodePath(tc.profile)))
				if err != nil {
					t.Fatal(err)
				}
				var saved map[string]json.RawMessage
				if err := json.Unmarshal(raw, &saved); err != nil {
					t.Fatalf("%s saved advancements: %v", tc.profile, err)
				}
				for _, id := range []string{"advdamage:control", "advdamage:second"} {
					if body, ok := saved[id]; ok != tc.shouldLoad {
						t.Errorf("%s saved %s progress = %s, want present = %t", tc.profile, id, body, tc.shouldLoad)
					}
				}
			}
		})
	}
}

func nativeAdvancementDecodePath(profile string) string {
	return filepath.Join("world", "players", "advancements", server.DashUUID(server.OfflineUUID(profile))+".json")
}
