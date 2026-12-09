//go:build blackbox

package blackbox

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestDedicatedBiomeNativeSaveParity(t *testing.T) {
	const meadow = "parity:dry_meadow"
	const desert = "minecraft:desert"
	const inspectCenter = "execute if biome 10 -58 10 "
	const inspectNeighbor = "execute if biome 4 -58 10 "
	const save = "Saving the game (this may take a moment!)Saved the game"
	jar := blackboxJar(t)
	for _, pair := range [][2]string{{"vanilla", "mc-go"}, {"mc-go", "vanilla"}} {
		writer, reader := pair[0], pair[1]
		t.Run(writer+"-to-"+reader, func(t *testing.T) {
			source := t.TempDir()
			worldDir := filepath.Join(source, "world")
			preset := world.DefaultFlatPreset()
			preset.Biome = meadow
			if err := world.WriteLevel(world.LevelData{Dir: worldDir, LevelName: "world",
				Generator: "flat", Flat: preset, Seed: 72, Spawn: [3]int{8, -60, 8}}); err != nil {
				t.Fatal(err)
			}
			files := make(map[string]string)
			addFlatBiomePack(t, files, "biome_pin", false)
			control, stop := startDedicatedBiomeControl(t, jar, source, writer, files)
			checkRCONIPv4Reply(t, control, 91, inspectCenter+meadow, "Test passed")
			checkRCONIPv4Reply(t, control, 92, "fillbiome 8 -60 8 12 -56 12 "+desert,
				"8 biome entry/entries set between 8, -60, 8 and 12, -56, 12")
			checkRCONIPv4Reply(t, control, 93, inspectCenter+desert, "Test passed")
			checkRCONIPv4Reply(t, control, 94, inspectNeighbor+meadow, "Test passed")
			checkRCONIPv4Reply(t, control, 95, "save-all flush", save)
			stop()
			assertNativeBiomeColumn(t, worldDir, meadow, desert)

			cold := t.TempDir()
			coldWorld := filepath.Join(cold, "world")
			copyVerifiedNormalColdWorld(t, worldDir, coldWorld, writer+" to "+reader)
			control, stop = startDedicatedBiomeControl(t, jar, cold, reader, nil)
			checkRCONIPv4Reply(t, control, 91, inspectCenter+desert, "Test passed")
			checkRCONIPv4Reply(t, control, 92, inspectCenter+meadow, "Test failed")
			checkRCONIPv4Reply(t, control, 93, inspectNeighbor+meadow, "Test passed")
			checkRCONIPv4Reply(t, control, 94, "save-all flush", save)
			stop()
			assertNativeBiomeColumn(t, coldWorld, meadow, desert)

			if writer == "vanilla" {
				for _, target := range []string{"vanilla", "mc-go"} {
					t.Run("missing-biome-"+target, func(t *testing.T) {
						dir := t.TempDir()
						saved := filepath.Join(dir, "world")
						copyVerifiedNormalColdWorld(t, worldDir, saved, "native biome fallback")
						level, err := world.ReadLevel(saved)
						if err != nil || level.Flat == nil {
							t.Fatalf("read flat settings: %v", err)
						}
						level.Flat.Biome = "minecraft:the_void"
						if err := world.WriteLevel(level); err != nil {
							t.Fatal(err)
						}
						if err := os.Rename(filepath.Join(saved, "datapacks", "biome_pin"), filepath.Join(dir, "disabled-pack")); err != nil {
							t.Fatal(err)
						}
						control, stop := startDedicatedBiomeControl(t, jar, dir, target, nil)
						checkRCONIPv4Reply(t, control, 91, inspectCenter+desert, "Test passed")
						checkRCONIPv4Reply(t, control, 92, inspectNeighbor+"minecraft:plains", "Test passed")
						checkRCONIPv4Reply(t, control, 93, inspectNeighbor+"minecraft:the_void", "Test failed")
						stop()
					})
				}
			}
		})
	}
}

func assertNativeBiomeColumn(t *testing.T, root, base, edit string) {
	t.Helper()
	assertNativeBiomeSection(t, root, -4, []int64{224303794618368}, base, edit)
}

func assertNativeBiomeSection(t *testing.T, root string, height int8, data []int64, palette ...string) {
	t.Helper()
	path := filepath.Join(world.DimensionDir(root, "minecraft:overworld"), "region", "r.0.0.mca")
	chunks, err := world.ReadRegionFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sections, _ := chunks[[2]int32{}]["sections"].(nbt.List)
	for _, item := range sections.Items {
		section, _ := item.(map[string]any)
		if section["Y"] != height {
			continue
		}
		items := make([]any, len(palette))
		for i, name := range palette {
			items[i] = name
		}
		want := map[string]any{
			"palette": nbt.List{Elem: nbt.TagString, Items: items},
			"data":    data,
		}
		if got := section["biomes"]; !reflect.DeepEqual(got, want) {
			t.Fatalf("saved section biomes = %#v, want %#v", got, want)
		}
		return
	}
	t.Fatalf("%s is missing column 0,0 section Y=%d", path, height)
}
