//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestDedicatedFlatWorldOptionsSaveParity(t *testing.T) {
	cases := []struct {
		name            string
		features, lakes int8
		overrides       any
	}{
		{"absent", 1, 0, nil},
		{"empty", 0, 1, nbt.List{Elem: nbt.TagEnd, Items: []any{}}},
		{"ordered", 1, 1, nbt.List{Elem: nbt.TagString, Items: []any{"minecraft:shipwrecks", "minecraft:mineshafts"}}},
		{"tag", 0, 0, "#flatfixture:selected"},
	}
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		for _, tc := range cases {
			t.Run(target+"/"+tc.name, func(t *testing.T) {
				port, rconPort := rconIPv4FixturePorts(t)
				dir := t.TempDir()
				worldDir := filepath.Join(dir, "world")
				if err := world.WriteLevel(world.LevelData{Dir: worldDir, LevelName: "world", Generator: "flat",
					Seed: 72, Spawn: [3]int{8, -60, 8}}); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(worldDir, "data", "minecraft", "world_gen_settings.dat")
				root, settings := readFlatWorldOptionsFixture(t, path)
				settings["features"], settings["lakes"] = tc.features, tc.lakes
				if tc.overrides == nil {
					delete(settings, "structure_overrides")
				} else {
					settings["structure_overrides"] = tc.overrides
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
				props := dedicatedConsoleProperties(rconPort, false)
				files := map[string]string{
					"world/datapacks/flatfixture/pack.mcmeta":                                                `{"pack":{"description":"flat save fixture","min_format":107,"max_format":107}}`,
					"world/datapacks/flatfixture/data/flatfixture/tags/worldgen/structure_set/selected.json": `{"values":["minecraft:mineshafts"]}`,
				}
				writeVanillaServerDir(t, dir, port, props, files)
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
				_, saved := readFlatWorldOptionsFixture(t, path)
				gotOverrides, present := saved["structure_overrides"]
				t.Logf("features=%v lakes=%v overrides=%#v (present=%t)", saved["features"], saved["lakes"], gotOverrides, present)
				if saved["features"] != tc.features || saved["lakes"] != tc.lakes ||
					present != (tc.overrides != nil) || !reflect.DeepEqual(gotOverrides, tc.overrides) {
					t.Errorf("want features=%d lakes=%d overrides=%#v", tc.features, tc.lakes, tc.overrides)
				}
			})
		}
	}
}

func readFlatWorldOptionsFixture(t *testing.T, path string) (any, map[string]any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	root, err := readGzipNBTBlackbox(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	settings, _ := root.(map[string]any)
	for _, key := range []string{"data", "dimensions", "minecraft:overworld", "generator", "settings"} {
		value := settings[key]
		settings, _ = value.(map[string]any)
		if settings == nil {
			t.Fatalf("%s: %s is %T, want compound", path, key, value)
		}
	}
	return root, settings
}
