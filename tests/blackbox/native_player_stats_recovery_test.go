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

	"mc-go/conformance"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestNativePlayerStatsRecoveryParity(t *testing.T) {
	jar := blackboxJar(t)
	currentStats := func(stats string) string {
		return fmt.Sprintf(`{"stats":%s,"DataVersion":%d}`, stats, world.DataVersion26_2)
	}
	cases := []struct {
		profile, raw string
		want         map[string]int32
	}{
		{"StatsUnknown", currentStats(`{"minecraft:mined":{"minecraft:stone":19,"minecraft:unregistered_block":51},"compat_probe:unknown":{"minecraft:stone":231,"minecraft:dirt":421},"minecraft:custom":{"minecraft:jump":7}}`), map[string]int32{"stone": 19, "jump": 7}},
		{"StatsBadEntry", currentStats(`{"minecraft:custom":{"minecraft:jump":7,"minecraft:sneak_time":"bad","minecraft:deaths":17},"minecraft:killed":true,"minecraft:mined":{"minecraft:stone":19}}`), map[string]int32{"jump": 7, "deaths": 17, "stone": 19}},
		{"StatsDuplicate", currentStats(`{"minecraft:custom":{"minecraft:jump":87},"minecraft:mined":{"minecraft:stone":19,"minecraft:stone":37},"minecraft:custom":{"minecraft:jump":7,"minecraft:deaths":17,"minecraft:deaths":"bad"}}`), map[string]int32{"jump": 7, "stone": 37}},
		{"StatsTruncated", `{"stats":{"minecraft:mined":{"minecraft:stone":19},"minecraft:custom":{"minecraft:jump":7}},"DataVersion":`, nil},
		{"StatsTrailing", currentStats(`{"minecraft:custom":{"minecraft:jump":7}}`) + "\n{}", nil},
	}
	files := make(map[string]string, len(cases))
	for _, tc := range cases {
		files[nativeStatsFixturePath(tc.profile)] = tc.raw
	}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			props := dedicatedConsoleProperties(rconPort, false)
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
					rows := giveAwardStats(t, peer, "after statistics load", func(conformance.Packet) {})
					if got := nativeStatsFixtureWireRows(rows); !maps.Equal(got, tc.want) {
						t.Errorf("login statistics = %v, want %v", got, tc.want)
					}
					got, err := os.ReadFile(filepath.Join(dir, nativeStatsFixturePath(tc.profile)))
					if err != nil || !bytes.Equal(got, []byte(tc.raw)) {
						t.Errorf("statistics file after login = %q, read error %v", got, err)
					}
				})
			}
			control := dedicatedConsoleRCON(t, rconPort)
			checkRCONIPv4Reply(t, control, 81, "stop", "Stopping the server")
			if code := wait(); code != 0 {
				t.Fatalf("RCON stop exited with code %d", code)
			}
			for _, tc := range cases {
				raw, err := os.ReadFile(filepath.Join(dir, nativeStatsFixturePath(tc.profile)))
				if err != nil {
					t.Fatal(err)
				}
				var saved struct {
					Stats       map[string]map[string]int32 `json:"stats"`
					DataVersion int                         `json:"DataVersion"`
				}
				if err := json.Unmarshal(raw, &saved); err != nil {
					t.Fatalf("%s saved statistics: %v", tc.profile, err)
				}
				got := map[string]int32{}
				for _, name := range []string{"stone", "dirt", "jump", "deaths", "sneak_time"} {
					category := "minecraft:custom"
					if name == "stone" || name == "dirt" {
						category = "minecraft:mined"
					}
					if count, ok := saved.Stats[category]["minecraft:"+name]; ok {
						got[name] = count
					}
				}
				if !maps.Equal(got, tc.want) || saved.DataVersion != world.DataVersion26_2 {
					t.Errorf("%s saved statistics = %v, version %d, want %v at version %d", tc.profile, got, saved.DataVersion, tc.want, world.DataVersion26_2)
				}
				if _, present := saved.Stats["compat_probe:unknown"]; present {
					t.Errorf("%s retained an unregistered statistic type", tc.profile)
				}
				for name := range tc.want {
					if duplicates := bytes.Count(raw, []byte(`"minecraft:`+name+`"`)); duplicates != 1 {
						t.Errorf("%s saved %d entries for %s, want one", tc.profile, duplicates, name)
					}
				}
				t.Logf("%s saved selected statistics %v", tc.profile, got)
			}
		})
	}
}

func nativeStatsFixturePath(profile string) string {
	return filepath.Join("world", "players", "stats", server.DashUUID(server.OfflineUUID(profile))+".json")
}

func nativeStatsFixtureWireRows(rows []statEntry) map[string]int32 {
	markers := map[[2]int32]string{}
	for _, name := range []string{"stone", "dirt"} {
		id, _ := server.BlockID(name)
		markers[[2]int32{0, id}] = name
	}
	for _, name := range []string{"jump", "deaths", "sneak_time"} {
		id, _ := server.CustomStatID(name)
		markers[[2]int32{8, id}] = name
	}
	out := map[string]int32{}
	for _, row := range rows {
		if name, ok := markers[[2]int32{row.cat, row.id}]; ok {
			out[name] = row.val
		}
	}
	return out
}
