//go:build blackbox

package blackbox

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestCartographerExplorerRestartParity(t *testing.T) {
	const first, cold = "FindShop", "NextShop"
	port := func() int {
		p, ok := freePort()
		if !ok {
			t.Fatal("no loopback port")
		}
		return p
	}
	jar := blackboxJar(t)
	java := func(dir, actor string, total int) cartographerReceipt {
		t.Helper()
		addr, say, wait := vanillaConsole(t, jar, port(), map[string]string{"level-type": "minecraft:normal", "generator-settings": "{}", "level-seed": "12345", "generate-structures": "true", "view-distance": "2", "simulation-distance": "2", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor(first, cold)}, dir)
		got := captureExplorerTrades(t, "vanilla", addr, filepath.Join(dir, "world"), actor, 2, total)
		say("stop")
		if code := wait(); code != 0 {
			t.Fatalf("vanilla exit %d", code)
		}
		return got
	}
	mcgo := func(dir, actor string, total int) cartographerReceipt {
		t.Helper()
		var runtime *server.Server
		root := filepath.Join(dir, "world")
		addr := startMcGoCfg(t, port(), func(s *server.Server) {
			runtime = s
			s.WorldDir = root
			s.ViewDistance, s.SimulationDistance = 2, 2
			if total == 3 {
				s.LevelType, s.WorldSeed, s.GenerateStructures = server.LevelTypeNormal, 12345, true
			}
			s.SetOpLevel(actor, 4)
			if err := s.LoadWorld(); err != nil {
				s.Stop()
				t.Fatalf("load explorer world before join: %v", err)
			}
		})
		if runtime.LevelType != server.LevelTypeNormal || runtime.WorldSeed != 12345 || !runtime.GenerateStructures || !runtime.World().Provided() {
			t.Fatal("normal world absent")
		}
		got := captureExplorerTrades(t, "mc-go", addr, root, actor, 2, total)
		runtime.Stop()
		return got
	}

	seedJava, seedGo := t.TempDir(), t.TempDir()
	j0 := java(seedJava, first, 3)
	checkExplorerTargets(t, j0, 0)
	g0 := mcgo(seedGo, first, 3)
	compareExplorerTrades(t, j0, g0)
	compareExplorerStarts(t, seedJava, seedGo, 3)

	javaReturn, goReturn := t.TempDir(), t.TempDir()
	copyVerifiedNormalColdWorld(t, filepath.Join(seedJava, "world"), filepath.Join(goReturn, "world"), "explorer Java to Go")
	copyVerifiedNormalColdWorld(t, filepath.Join(seedGo, "world"), filepath.Join(javaReturn, "world"), "explorer Go to Java")
	g1 := mcgo(goReturn, cold, 6)
	checkExplorerTargets(t, g1, 3)
	j1 := java(javaReturn, cold, 6)
	checkExplorerTargets(t, j1, 3)
	compareExplorerTrades(t, j1, g1)
	compareExplorerStarts(t, javaReturn, goReturn, 6)
}

// The second pair of merchants uses the exact same player origin,
// professions and random seeds. Only the saved map history has changed.
var explorerLocations = [...][2]int32{{-1056, -1568}, {1760, -1360}, {0, 224}, {-2560, 16}, {608, -1840}, {-480, -304}}

func checkExplorerTargets(t *testing.T, got cartographerReceipt, next int) {
	t.Helper()
	limit := next + 3
	for i := 0; i < len(got.stock); i += 2 {
		for _, item := range got.stock[i].Items {
			trade, _ := item.(map[string]any)
			sell, _ := trade["sell"].(map[string]any)
			if sell["id"] != "minecraft:filled_map" {
				continue
			}
			if next >= limit {
				t.Fatal("unexpected extra map")
			}
			fields, _ := sell["components"].(map[string]any)
			markers, _ := fields["minecraft:map_decorations"].(map[string]any)
			pin, _ := markers["+"].(map[string]any)
			want := explorerLocations[next]
			if fields["minecraft:map_id"] != int32(next) || pin["x"] != float64(want[0]) || pin["z"] != float64(want[1]) {
				t.Fatalf("expected map %d at %v, got %#v", next, want, fields)
			}
			next++
		}
	}
	if next != limit {
		t.Fatalf("expected map index %d, got %d", limit, next)
	}
}

func compareExplorerStarts(t *testing.T, a, b string, n int) {
	t.Helper()
	for _, pos := range explorerLocations[:n] {
		x, z := pos[0]>>4, pos[1]>>4
		read := func(dir string) map[string]any {
			t.Helper()
			path := filepath.Join(dir, "world", "dimensions", "minecraft", "overworld", "region", fmt.Sprintf("r.%d.%d.mca", x>>5, z>>5))
			rows, err := world.ReadRegionFile(path)
			if err != nil {
				t.Fatal(err)
			}
			rec := rows[[2]int32{x & 31, z & 31}]
			if rec["xPos"] != x || rec["zPos"] != z || rec["Status"] != "minecraft:structure_starts" {
				t.Fatalf("missing remote start %d,%d in %s, status %v", x, z, path, rec["Status"])
			}
			if stamp, ok := rec["LastUpdate"].(int64); !ok || stamp < 0 {
				t.Fatalf("missing game time %v", rec["LastUpdate"])
			}
			// These separate runs save at different world ages.
			delete(rec, "LastUpdate")
			st, _ := rec["structures"].(map[string]any)
			starts, _ := st["starts"].(map[string]any)
			used := 0
			for id, v := range starts {
				s, _ := v.(map[string]any)
				if s["references"] != int32(1) {
					continue
				}
				children, _ := s["Children"].(nbt.List)
				if len(children.Items) == 0 || s["id"] != id || s["ChunkX"] != x || s["ChunkZ"] != z {
					t.Fatalf("invalid start %s at %d,%d", id, x, z)
				}
				used++
			}
			if used != 1 {
				t.Fatalf("expected one referenced start in %d,%d, found %d", x, z, used)
			}
			return rec
		}
		want, got := read(a), read(b)
		if !reflect.DeepEqual(want, got) {
			for key, val := range want {
				if !reflect.DeepEqual(val, got[key]) {
					t.Errorf("start %d,%d field %s differs", x, z, key)
				}
			}
			t.Errorf("start %d,%d differs", x, z)
		}
	}
}
