//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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
					writeWorldGenerationOptions(t, path, root)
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

func TestDedicatedFlatLayerSaveParity(t *testing.T) {
	cases := []struct {
		name   string
		layers any
		want   []any
	}{
		{name: "empty-list", layers: nbt.List{}},
		{name: "empty-byte-array", layers: []byte{}},
		{name: "coerced-heights", layers: nbt.List{Elem: nbt.TagCompound, Items: []any{
			map[string]any{"block": "minecraft:bedrock", "height": int16(1)},
			map[string]any{"block": "minecraft:dirt", "height": int8(0)},
		}}, want: []any{
			map[string]any{"block": "minecraft:bedrock", "height": int32(1)},
			map[string]any{"block": "minecraft:dirt", "height": int32(0)},
		}},
		{name: "height-limit", layers: nbt.List{Elem: nbt.TagCompound, Items: []any{
			map[string]any{"block": "minecraft:bedrock", "height": int32(4064)},
		}}, want: []any{
			map[string]any{"block": "minecraft:bedrock", "height": int32(4064)},
		}},
	}
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		for _, tc := range cases {
			t.Run(target+"/"+tc.name, func(t *testing.T) {
				port, rconPort := rconIPv4FixturePorts(t)
				dir := t.TempDir()
				worldDir := filepath.Join(dir, "world")
				path := filepath.Join(worldDir, "data", "minecraft", "world_gen_settings.dat")
				if err := world.WriteLevel(world.LevelData{Dir: worldDir, LevelName: "world", Generator: "flat",
					Seed: 72, Spawn: [3]int{8, -60, 8}}); err != nil {
					t.Fatal(err)
				}
				root, data := readWorldGenerationOptions(t, path)
				flatWorldGenerationSettings(data)["layers"] = tc.layers
				writeWorldGenerationOptions(t, path, root)
				writeVanillaServerDir(t, dir, port, dedicatedConsoleProperties(rconPort, false), nil)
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
				layers, ok := flatWorldGenerationSettings(saved)["layers"].(nbt.List)
				if !ok || !slices.EqualFunc(layers.Items, tc.want, reflect.DeepEqual) {
					t.Errorf("saved layers = %#v, want %v", layers, tc.want)
				}
			})
		}
	}
}

func flatWorldGenerationSettings(options map[string]any) map[string]any {
	dimensions := options["dimensions"].(map[string]any)
	overworld := dimensions["minecraft:overworld"].(map[string]any)
	generator := overworld["generator"].(map[string]any)
	return generator["settings"].(map[string]any)
}

func writeWorldGenerationOptions(t *testing.T, path string, root any) {
	t.Helper()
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
