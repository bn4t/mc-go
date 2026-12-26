//go:build blackbox

package blackbox

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// statisticsSeed spans the nine registry domains. Use the same first
// stone stack and drop-action keys for the wire and restart tests.
func statisticsSeed(t *testing.T, size int) map[string]map[string]int32 {
	t.Helper()
	table := map[string]map[string]int32{}
	for j, n := range []string{"mined", "crafted", "used", "broken", "picked_up", "dropped", "killed", "killed_by", "custom"} {
		cat := map[string]int32{}
		table["minecraft:"+n] = cat
		for i := 0; i < size; i++ {
			name, ok := world.ItemName(int32((17*i)%227 + 1))
			if !ok {
				t.Fatal(i)
			}
			switch j {
			case 0:
				if i >= 3 {
					continue
				}
				name = []string{"dirt", "stone", "deepslate"}[i]
			case 6, 7:
				if i >= 3 {
					continue
				}
				name = []string{"zombie", "cow", "guardian"}[i]
			case 8:
				if i >= 3 {
					continue
				}
				name = []string{"drop", "jump", "play_record"}[i]
			}
			cat["minecraft:"+name] = int32(j*100 + i + 1)
		}
	}

	return table
}

// TestNativeStatisticsHandoff checks the ordered responses after two
// complete world transfers, plus every named counter on disk after
// the player has left each server.
func TestNativeStatisticsHandoff(t *testing.T) {
	jar := blackboxJar(t)
	files := make(map[string]string)
	var actors []string
	cases := []struct {
		size    int
		digests [3]string
	}{
		{1, [3]string{
			"fdd86b271b9dfec61153b531ed6cb48c59b137195ddb84ac0088d7f1ade5d496",
			"20b3cad79d78853d1561fdc7cf2ee9558200139134fc925ecd9c9d1b3eaf2c1a",
			"c18f914db48065fe740ff65acab98892c9bff57d784966579940c79e05672971",
		}},
		{2, [3]string{
			"c6a9b08ce489639df953d11e9153f31c62bc5e740f9cc03a72049c316f2f7eae",
			"69603bcd941110de4a8d6ee358c0d7ed05fe0002e1e5379633ab33300612fe4a",
			"84cc7fb5ec266fdeed70f47db29f2fcfd90a951e50e5b6bd8bd5dd176b80b738",
		}},
		{4, [3]string{
			"908a53a006cdc1b110cdbd65831313e590477ab7afdf6b0d2b674eb2ecf32bbc",
			"9c77384e00e0ced695f2ece59cb9858c981836eecb5df1987545d04d09537cf9",
			"1dc4ff1c130156da7b244c69f32805c4bc3ab50a5052fbf95b06b37bf8b40ea7",
		}},
		{8, [3]string{
			"de8da058472771c4b909a768c3abfe0ba2d87dcd55b7e52fb6041686b4c48205",
			"538f9c1e830f108d82b300988d8b2d5dde16ca6c86d7477be7a3ef37703b75e6",
			"4d464bb4e7c6073f9fc7f2a77a21c809f51e50080153517e6014c8673a189ba0",
		}},
		{17, [3]string{
			"fc4c0ea0a627933142e43b1b41d7a1b74027d796e1ddf8fee8ab11a6b01d9efc",
			"72442a8c229292b822e618de115d07148ba0b00ba9270a22f89dbc065d0355b2",
			"cc82d2fdba9b451a7014a3fdedd0e0ae89b7d426860cab2a35ae1d5d4dc78a92",
		}},
		{71, [3]string{
			"4fee05fa531cdc598e8281f75b21cfc24bdacbb91c8b37f0ba2f969c542b1c50",
			"26ef410565bbe32e8cdfcc69b52b76d756c183dbdd7fa36481e0148d592cfa64",
			"f1ce5b191997e617be7d4f625e3456e20962dca0e74f2fd64c0aa71842e1be81",
		}},
	}
	// Saved clock and last time observed on the wire for each profile.
	savedTime, liveTime := map[string]int32{}, map[string]int32{}
	for _, tc := range cases {
		size := tc.size
		actor := fmt.Sprintf("Awards%d", size)
		actors = append(actors, actor)
		table := statisticsSeed(t, size)
		raw, err := json.Marshal(map[string]any{"stats": table, "DataVersion": world.DataVersion26_2})
		if err != nil {
			t.Fatal(err)
		}
		filename := nativeStatsFixturePath(actor)
		files[filename] = string(raw)
	}
	files["ops.json"] = opsJSONFor(actors...)
	var prior string
	for round, host := range []string{"vanilla", "mc-go", "vanilla"} {
		dir := t.TempDir()
		if !t.Run(fmt.Sprintf("%d-%s", round, host), func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			props := dedicatedConsoleProperties(rconPort, false)
			props["max-players"] = "16"
			props["command-spam-threshold-seconds"] = "0"
			seed := map[string]string{"ops.json": files["ops.json"]}
			if round == 0 {
				seed = files
			} else {
				copyVerifiedNormalColdWorld(t, filepath.Join(prior, "world"), filepath.Join(dir, "world"), "statistics to "+host)
			}
			var addr string
			var wait func() int
			if host == "vanilla" {
				addr, _, wait = vanillaConsole(t, jar, port, props, seed, dir)
			} else {
				writeVanillaServerDir(t, dir, port, props, seed)
				p := startDedicatedConsole(t, dir, port)
				addr, wait = p.addr, p.wait
			}
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Second)
			defer cancel()
			objective := fmt.Sprintf("readback%d", round)
			for index, actor := range actors {
				t.Run(actor, func(t *testing.T) {
					c := compactSaveOpen(t, ctx, addr, 776, actor)
					clock := &combatClock{t: t, peer: c}
					if actor == actors[0] {
						clock.freeze()
						clock.command("scoreboard objectives add "+objective+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
					}
					clock.age = clock.now()
					clock.waitForPlayerClock(objective)
					clock.waitPlayerFrames(objective, 1)
					rows := giveAwardStats(t, c, "round", func(conformance.Packet) {})
					out := make([]string, len(rows))
					for i, r := range rows {
						if r.cat == 8 && r.id >= 1 && r.id <= 4 {
							if r.val <= savedTime[actor] || liveTime[actor] > 0 && r.val != liveTime[actor] {
								t.Fatalf("%s timer %+v after save %d, other timer %d", actor, r, savedTime[actor], liveTime[actor])
							}
							liveTime[actor] = r.val
							r.val = -1
						}
						out[i] = fmt.Sprintf("%d/%d/%d", r.cat, r.id, r.val)
					}
					// Compare complete ordered 26.2 triples. Only the four live
					// clocks vary with the duration of the login.
					got := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(out, ","))))
					if want := cases[index].digests[round]; got != want {
						t.Fatalf("login digest %s want %s, rows %v", got, want, rows)
					}
					if round < 2 {
						sendCreativeBudgetStack(t, c, 36, "stone", int32(3+round))
						var b protocol.Buffer
						b.VarInt(3)
						b.Position(0, 0, 0)
						b.Byte(1)
						b.VarInt(1)
						sendChatWirePacket(t, c, server.IDPlayPlayerActionSB, b.Bytes())
						clock.waitPlayerFrames(objective, 1)
						clock.command("kill @e[type=item]", "commands.kill.success.single")
					}
				})
			}
			control := dedicatedConsoleRCON(t, rconPort)
			checkRCONIPv4Reply(t, control, 81, "stop", "Stopping the server")
			if code := wait(); code != 0 {
				t.Fatalf("stop exit %d", code)
			}
			for index, actor := range actors {
				raw, err := os.ReadFile(filepath.Join(dir, nativeStatsFixturePath(actor)))
				if err != nil {
					t.Fatal(err)
				}
				var got struct {
					Stats       map[string]map[string]int32
					DataVersion int
				}
				if err := json.Unmarshal(raw, &got); err != nil {
					t.Fatal(err)
				}
				now := got.Stats["minecraft:custom"]["minecraft:play_time"]
				if liveTime[actor] == 0 || now < liveTime[actor] {
					t.Fatalf("%s saved time %d, live %d", actor, now, liveTime[actor])
				}
				savedTime[actor] = now
				liveTime[actor] = 0
				want := statisticsSeed(t, cases[index].size)
				want["minecraft:dropped"]["minecraft:stone"] += []int32{3, 7, 7}[round]
				custom := want["minecraft:custom"]
				custom["minecraft:drop"] += []int32{1, 2, 2}[round]
				custom["minecraft:leave_game"] = int32(round + 1)
				for _, name := range []string{"play_time", "total_world_time", "time_since_rest", "time_since_death"} {
					custom["minecraft:"+name] = now
				}
				if got.DataVersion != world.DataVersion26_2 || !reflect.DeepEqual(got.Stats, want) {
					t.Fatalf("%s stopped counters %+v, want %v at %d", actor, got, want, world.DataVersion26_2)
				}
			}
		}) {
			break
		}
		prior = dir
	}
}
