package blackbox

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestLegacyPlayerStatsLoginBeforeNativeSave(t *testing.T) {
	dir := t.TempDir()
	dataPath := filepath.Join(dir, "legacy.json")
	worldDir := filepath.Join(dir, "world")
	cases, want := writeLegacyPlayerStats(t, dataPath)
	var running *server.Server
	addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
		running = s
		s.DataPath = dataPath
		s.WorldDir = worldDir
		s.LevelType = server.LevelTypeFlat
		s.GenerateStructures = false
		s.GameMode = server.GameModeAdventure
		s.ViewDistance = 2
		s.SimulationDistance = 2
		if err := s.LoadWorld(); err != nil {
			s.Stop()
			t.Fatal(err)
		}
		if err := s.LoadServerData(); err != nil {
			s.Stop()
			t.Fatal(err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	for _, tc := range cases {
		client := compactSaveOpen(t, ctx, addr, 776, tc.name)
		t.Run(tc.name+"-first-query", func(t *testing.T) {
			checkLegacyPlayerStatsWire(t, client, want)
		})
	}
	// Capture both players while they are still admitted. A subsequent
	// disconnect can publish another cut with additional timed counters.
	if err := running.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.name+"-export", func(t *testing.T) {
			id := server.DashUUID(server.OfflineUUID(tc.name))
			raw, err := os.ReadFile(filepath.Join(worldDir, "players", "stats", id+".json"))
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("Go active native stats %s SHA-256 %x %s", id, sha256.Sum256(raw), raw)
			var got struct {
				Stats       map[string]map[string]int32
				DataVersion int
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if got.DataVersion != world.DataVersion26_2 {
				t.Errorf("DataVersion = %d, want %d", got.DataVersion, world.DataVersion26_2)
			}
			var wantStats map[string]map[string]int32
			if err := json.Unmarshal([]byte(tc.wantStats), &wantStats); err != nil {
				t.Fatal(err)
			}
			for category, entries := range wantStats {
				for name, expected := range entries {
					if actual, exists := got.Stats[category][name]; !exists || actual != expected {
						t.Errorf("exported statistic %s/%s = %d (present %t), want %d", category, name, actual, exists, expected)
					}
				}
			}
		})
	}
}
