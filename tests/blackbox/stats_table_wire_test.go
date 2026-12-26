//go:build blackbox

package blackbox

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestStatisticsTableParity(t *testing.T) {
	dir := t.TempDir()
	files := make(map[string]string)
	var actors []string
	initial := map[string][2]int32{}
	cases := []struct {
		size, rows int
		digest     string
	}{
		{1, 13, "48859f65c3d8046bc70ea302638459b6851da40d034950fcb8d0b850492e3341"},
		{2, 22, "aed87e78d3dbd8680410ec632ed522569145dda427fa85c44ea1a3cb98141835"},
		{3, 31, "01c71c1d7664f742a3e349c382a8e0edf11d79c4cfe322c24b52a09fa6fcc645"},
		{4, 36, "3e75b69b2bf14c92962bac787939a03b63d9030e33c3ad2d7e8c6738c13f685f"},
		{5, 41, "25f32e05b5fcc4c99cc9b3ffc3fc84586b405a9632ea01f5bbc07e39d64e2297"},
		{7, 51, "e4662b5e6b024e359acb72c39e085ec3f303b2c7a3aca7d3ba1f7ca773197449"},
		{8, 56, "c3d2c9088571669c034df7c23b5d6708ae9d001bcb7290c2a809384902a80745"},
		{9, 61, "fd0e44a99da28eda6ffbc5b213a448d94fbe2fb95f6174abbe9f692e923a18e1"},
		{15, 91, "955afb000e22071b9c16ea719ebae07cfeeb7597f3a570c71fa7ebd61317f4ad"},
		{16, 96, "1ef4f180e97ac9f6be983e5eed38c1ac9141d8b48555af90294e81fdb4cf80bc"},
		{17, 101, "1b319590083f5bba9257ea736da81edfb7f47133cc99ede198cd7c38c49c3135"},
		{37, 201, "2aaab8a0f57ed6b191ef104f2640e66ac7ca8132a20cb1349d1a40fedcd8f009"},
		{71, 371, "34013a3521f6745ac2347be093133120916b99847bebaf66695de235e6e47d55"},
	}
	for _, tc := range cases {
		size := tc.size
		actor := fmt.Sprintf("Awards%d", size)
		actors = append(actors, actor)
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
		table["minecraft:dropped"]["minecraft:stone"] = math.MaxInt32 - 1
		table["minecraft:custom"]["minecraft:drop"] = math.MaxInt32
		switch size {
		case 1:
			table["minecraft:dropped"]["minecraft:stone"] = -7
			table["minecraft:custom"]["minecraft:drop"] = -2
		case 2:
			table["minecraft:dropped"]["minecraft:stone"] = math.MinInt32
			table["minecraft:custom"]["minecraft:drop"] = math.MinInt32 + 1
		case 3:
			table["minecraft:dropped"]["minecraft:stone"] = math.MaxInt32 - 4
			table["minecraft:custom"]["minecraft:drop"] = math.MaxInt32 - 2
		}
		initial[actor] = [2]int32{table["minecraft:dropped"]["minecraft:stone"], table["minecraft:custom"]["minecraft:drop"]}
		raw, err := json.Marshal(map[string]any{"stats": table, "DataVersion": world.DataVersion26_2})
		if err != nil {
			t.Fatal(err)
		}
		filename := nativeStatsFixturePath(actor)
		files[filename] = string(raw)
		path := filepath.Join(dir, strings.TrimPrefix(filename, "world/"))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0644); err != nil {
			t.Fatal(err)
		}
	}
	files["ops.json"] = opsJSONFor(actors...)
	h := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "command-spam-threshold-seconds": "0", "view-distance": "3"}, files, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 3; s.WorldDir = dir })
	defer h.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", h.vanilla}, {"mc-go", h.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 250*time.Second)
			defer cancel()
			for index, actor := range actors {
				tc := cases[index]
				t.Run(actor, func(t *testing.T) {
					c := compactSaveOpen(t, ctx, host.addr, 776, actor)
					clock := &combatClock{t: t, peer: c}
					if actor == actors[0] {
						// No previous player can donate an item pickup to the next case.
						clock.freeze()
						clock.command("scoreboard objectives add stoneDrops minecraft.dropped:minecraft.stone", "commands.scoreboard.objectives.add.success")
						clock.command("scoreboard objectives add dropActions minecraft.custom:minecraft.drop", "commands.scoreboard.objectives.add.success")
						clock.command("scoreboard objectives add tableFrame minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
					}
					clock.age = clock.now()
					clock.waitForPlayerClock("tableFrame")
					var previous int32
					read := func(phase string) []statEntry {
						t.Helper()
						clock.waitPlayerFrames("tableFrame", 1)
						rows := giveAwardStats(t, c, phase, func(conformance.Packet) {})
						var tick int32
						for i, r := range rows {
							if r.cat == 8 && r.id >= 1 && r.id <= 4 {
								if r.val <= previous || tick > 0 && tick != r.val {
									t.Fatalf("%s time %+v, previous %d other %d", phase, r, previous, tick)
								}
								tick = r.val
								rows[i].val = -1
							}
						}
						previous = tick
						return rows
					}
					// Ordered category/ID/value triples from 26.2, normalized only
					// for the four advancing time counters checked by read.
					rows := read("cold")
					values := make([]string, len(rows))
					for i, r := range rows {
						values[i] = fmt.Sprintf("%d/%d/%d", r.cat, r.id, r.val)
					}
					digest := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(values, ","))))
					if len(rows) != tc.rows || digest != tc.digest {
						t.Fatalf("first %d rows digest %s, want %d rows %s, entries %+v", len(rows), digest, tc.rows, tc.digest, rows)
					}
					start := initial[actor]
					for j := int32(1); j <= 2; j++ {
						sendCreativeBudgetStack(t, c, 36, "stone", 3)
						var b protocol.Buffer
						b.VarInt(3)
						b.Position(0, 0, 0)
						b.Byte(1)
						b.VarInt(j)
						sendChatWirePacket(t, c, server.IDPlayPlayerActionSB, b.Bytes())
						rows = read(fmt.Sprintf("drop-%d", j))
						stone := int32(min(int64(start[0])+int64(j)*3, math.MaxInt32))
						drop := int32(min(int64(start[1])+int64(j), math.MaxInt32))
						want := []statEntry{{8, 4, -1}, {8, 1, -1}, {8, 3, -1}, {8, 2, -1}, {5, 1, stone}, {8, 24, drop}}
						if !slices.Equal(rows, want) {
							t.Fatalf("drop %d rows %+v, want %+v", j, rows, want)
						}
						if items, actions := clock.playerScore("stoneDrops"), clock.playerScore("dropActions"); items != int64(3*j) || actions != int64(j) {
							t.Fatalf("drop %d scoreboard credited %d items and %d actions", j, items, actions)
						}
					}
					clock.command("kill @e[type=item]", "commands.kill.success.multiple")
				})
			}
		})
	}
}
