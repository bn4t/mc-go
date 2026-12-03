package blackbox

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
	publicserver "mc-go/server"
)

type legacyPlayerStats struct {
	name      string
	order     []string
	wantStats string
}

func writeLegacyPlayerStats(t *testing.T, path string) ([]legacyPlayerStats, []statEntry) {
	t.Helper()
	key := func(category int32, find func(string) (int32, bool), name string, value int32) statEntry {
		t.Helper()
		id, ok := find(name)
		if !ok {
			t.Fatalf("unknown fixture statistic %d/%s", category, name)
		}
		return statEntry{category, id, value}
	}
	minedStone := key(0, server.BlockID, "stone", 11)
	minedDirt := key(0, server.BlockID, "dirt", 13)
	jump := key(8, server.CustomStatID, "jump", 5)
	want := []statEntry{
		minedStone, minedDirt, key(0, server.BlockID, "granite", 8),
		key(2, world.ItemID, "stick", 29),
		key(6, server.EntityTypeID, "skeleton", 3), key(6, server.EntityTypeID, "zombie", 9),
		jump, key(8, server.CustomStatID, "damage_dealt", 17),
	}
	compactKey := func(stat statEntry) string { return fmt.Sprintf("%d:%d", stat.cat, stat.id) }
	stats := make(map[string]int32, len(want))
	for _, stat := range want {
		stats[compactKey(stat)] = stat.val
	}
	const custom = `"minecraft:custom":{"minecraft:damage_dealt":17,"minecraft:jump":5}`
	const killed = `"minecraft:killed":{"minecraft:skeleton":3,"minecraft:zombie":9}`
	const mined = `"minecraft:mined":{"minecraft:dirt":13,"minecraft:granite":8,"minecraft:stone":11}`
	const used = `"minecraft:used":{"minecraft:stick":29}`
	cases := []legacyPlayerStats{
		{name: "UnorderedStats", wantStats: "{" + custom + "," + killed + "," + mined + "," + used + "}"},
		{
			name: "PartialStats", order: []string{compactKey(minedStone), compactKey(minedDirt), compactKey(jump)},
			wantStats: `{"minecraft:mined":{"minecraft:stone":11,"minecraft:dirt":13,"minecraft:granite":8},` +
				`"minecraft:custom":{"minecraft:jump":5,"minecraft:damage_dealt":17},` + killed + "," + used + "}",
		},
	}
	type legacyPlayer struct {
		Health     float32          `json:"health"`
		Food       int32            `json:"food"`
		Saturation float32          `json:"saturation"`
		Stats      map[string]int32 `json:"stats"`
		StatsOrder []string         `json:"stats_order,omitempty"`
	}
	file := struct {
		Version int                     `json:"version"`
		Players map[string]legacyPlayer `json:"players"`
	}{Version: 3, Players: map[string]legacyPlayer{}}
	for _, tc := range cases {
		file.Players[tc.name] = legacyPlayer{Health: 20, Food: 20, Saturation: 5, Stats: stats, StatsOrder: tc.order}
	}
	raw, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("legacy compact input SHA-256 %x %s", sha256.Sum256(raw), raw)
	return cases, want
}

func checkLegacyPlayerStatsWire(t *testing.T, client *conformance.PlayClient, want []statEntry) {
	t.Helper()
	mixedSend(t, client, server.IDPlayClientStatusSB, []byte{1})
	p := mixedWait(t, client, func(p conformance.Packet) bool { return p.ID == server.LatestVersion().IDs.PlayAwardStats })
	reader := protocol.NewPacketReader(p.Data)
	count, err := reader.VarInt()
	if err != nil || count < 0 || int(count) > reader.Remaining()/3 {
		t.Fatalf("Award Statistics count %d: %v", count, err)
	}
	rows := make([]statEntry, 0, count)
	got := map[[2]int32]int32{}
	for i := int32(0); i < count; i++ {
		category, catErr := reader.VarInt()
		id, idErr := reader.VarInt()
		value, valErr := reader.VarInt()
		if catErr != nil || idErr != nil || valErr != nil {
			t.Fatalf("Award Statistics row %d: %v %v %v", i, catErr, idErr, valErr)
		}
		key := [2]int32{category, id}
		if _, duplicate := got[key]; duplicate {
			t.Fatalf("duplicate Award Statistics row %v", key)
		}
		got[key] = value
		rows = append(rows, statEntry{category, id, value})
	}
	if reader.Remaining() != 0 {
		t.Fatalf("Award Statistics has %d trailing bytes", reader.Remaining())
	}
	t.Logf("Award Statistics payload %x rows %+v", p.Data, rows)
	for _, stat := range want {
		if value, exists := got[[2]int32{stat.cat, stat.id}]; !exists || value != stat.val {
			t.Errorf("Award Statistics %d/%d = %d (present %t), want %d", stat.cat, stat.id, value, exists, stat.val)
		}
	}
}

func TestLegacyPlayerStatsNativeSave(t *testing.T) {
	dir := t.TempDir()
	s := publicserver.New("127.0.0.1:0")
	s.DataPath = filepath.Join(dir, "legacy.json")
	s.WorldDir = filepath.Join(dir, "world")
	s.LevelType = "flat"
	s.GenerateStructures = false
	t.Cleanup(s.Stop)
	cases, want := writeLegacyPlayerStats(t, s.DataPath)
	if err := s.LoadServerData(); err != nil {
		t.Fatal(err)
	}
	if err := s.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := server.DashUUID(server.OfflineUUID(tc.name))
			raw, err := os.ReadFile(filepath.Join(s.WorldDir, "players", "stats", id+".json"))
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("Go native stats %s SHA-256 %x %s", id, sha256.Sum256(raw), raw)
			var got struct {
				Stats       map[string]map[string]int32
				DataVersion int
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			var wantStats map[string]map[string]int32
			if err := json.Unmarshal([]byte(tc.wantStats), &wantStats); err != nil {
				t.Fatal(err)
			}
			if got.DataVersion != world.DataVersion26_2 || !reflect.DeepEqual(got.Stats, wantStats) {
				t.Errorf("typed native stats = %+v, want DataVersion %d and stats %v", got, world.DataVersion26_2, wantStats)
			}
			if wantRaw := fmt.Sprintf(`{"stats":%s,"DataVersion":%d}`, tc.wantStats, world.DataVersion26_2); string(raw) != wantRaw {
				t.Errorf("ordered native stats = %s, want %s", raw, wantRaw)
			}
		})
	}
	t.Run("official-readback", func(t *testing.T) {
		jar := blackboxJar(t)
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
		defer cancel()
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for official stats readback")
		}
		props := map[string]string{
			"view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
		}
		addr, _ := startVanillaInDir(t, jar, port, props, nil, dir)
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				client := compactSaveOpen(t, ctx, addr, 776, tc.name)
				checkLegacyPlayerStatsWire(t, client, want)
			})
		}
	})
}
