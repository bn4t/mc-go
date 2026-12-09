//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestDedicatedWorldGenerationFlagsSaveParity(t *testing.T) {
	cases := []struct {
		name                 string
		savedFlags           map[string]int8
		fresh                bool
		configuredStructures bool
		wantStructures       int8
		wantBonusChest       int8
		wantSeed             int64
	}{
		{name: "saved-flags", savedFlags: map[string]int8{"generate_structures": 0, "bonus_chest": 1},
			configuredStructures: true, wantBonusChest: 1, wantSeed: 72},
		{name: "omitted-flags", wantStructures: 1, wantSeed: 72},
		{name: "fresh-world", fresh: true, wantSeed: 73},
	}
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		for _, tc := range cases {
			t.Run(target+"/"+tc.name, func(t *testing.T) {
				port, rconPort := rconIPv4FixturePorts(t)
				dir := t.TempDir()
				worldDir := filepath.Join(dir, "world")
				path := filepath.Join(worldDir, "data", "minecraft", "world_gen_settings.dat")
				if !tc.fresh {
					if err := world.WriteLevel(world.LevelData{Dir: worldDir, LevelName: "world", Generator: "flat",
						Seed: 72, Spawn: [3]int{8, -60, 8}}); err != nil {
						t.Fatal(err)
					}
					root, data := readWorldGenerationOptions(t, path)
					delete(data, "generate_structures")
					delete(data, "bonus_chest")
					for key, value := range tc.savedFlags {
						data[key] = value
					}
					var compressed bytes.Buffer
					writer := gzip.NewWriter(&compressed)
					if err := nbt.WriteNamed(writer, "", root); err != nil {
						t.Fatal(err)
					}
					if err := writer.Close(); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, compressed.Bytes(), 0644); err != nil {
						t.Fatal(err)
					}
				}
				props := dedicatedConsoleProperties(rconPort, false)
				props["level-seed"] = "73"
				props["generate-structures"] = strconv.FormatBool(tc.configuredStructures)
				writeVanillaServerDir(t, dir, port, props, nil)
				var wait func() int
				if target == "vanilla" {
					_, _, wait = vanillaConsoleExisting(t, jar, port, dir)
				} else {
					wait = startDedicatedConsole(t, dir, port).wait
				}
				control := dedicatedConsoleRCON(t, rconPort)
				checkRCONIPv4Reply(t, control, 81, "stop", "Stopping the server")
				if code := wait(); code != 0 {
					t.Fatalf("RCON stop exited with code %d", code)
				}
				_, saved := readWorldGenerationOptions(t, path)
				t.Logf("saved seed=%v structures=%v bonus chest=%v", saved["seed"], saved["generate_structures"], saved["bonus_chest"])
				if saved["seed"] != tc.wantSeed || saved["generate_structures"] != tc.wantStructures || saved["bonus_chest"] != tc.wantBonusChest {
					t.Errorf("want saved seed=%d structures=%d bonus chest=%d", tc.wantSeed, tc.wantStructures, tc.wantBonusChest)
				}
			})
		}
	}
}

func readWorldGenerationOptions(t *testing.T, path string) (any, map[string]any) {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	root, err := readGzipNBTBlackbox(file)
	if err != nil {
		t.Fatal(err)
	}
	compound, _ := root.(map[string]any)
	data, ok := compound["data"].(map[string]any)
	if !ok {
		t.Fatalf("%s has no SavedData payload", path)
	}
	return root, data
}
