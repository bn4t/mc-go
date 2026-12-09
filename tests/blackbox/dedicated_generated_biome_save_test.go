//go:build blackbox

package blackbox

import (
	"os"
	"path/filepath"
	"testing"

	"mc-go/internal/world"
)

func TestDedicatedGeneratedBiomeNativeSaveParity(t *testing.T) {
	const meadow = "parity:dry_meadow"
	const ocean = "minecraft:ocean"
	const forest = "minecraft:forest"
	const plains = "minecraft:plains"
	const east = "execute if biome 10 98 10 "
	const west = "execute if biome 2 98 10 "
	const save = "Saving the game (this may take a moment!)Saved the game"
	const section = 6
	// Each edit covers two quart cells on each axis within the same section.
	initialCells := []int64{3422604288}
	roundTripCells := []int64{-6510797683515129856, 0}
	jar := blackboxJar(t)
	source := t.TempDir()
	worldDir := filepath.Join(source, "world")
	if err := world.WriteLevel(world.LevelData{Dir: worldDir, LevelName: "world",
		Generator: "normal", Seed: 12345, Spawn: [3]int{8, 64, 8}}); err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string)
	addFlatBiomePack(t, files, "biome_pin", false)
	control, stop := startDedicatedBiomeControl(t, jar, source, "vanilla", files)
	checkRCONIPv4Reply(t, control, 91, east+ocean, "Test passed")
	checkRCONIPv4Reply(t, control, 92, west+ocean, "Test passed")
	checkRCONIPv4Reply(t, control, 93, "fillbiome 8 96 8 12 100 12 "+meadow,
		"8 biome entry/entries set between 8, 96, 8 and 12, 100, 12")
	checkRCONIPv4Reply(t, control, 94, east+meadow, "Test passed")
	checkRCONIPv4Reply(t, control, 95, "save-all flush", save)
	stop()
	assertNativeBiomeSection(t, worldDir, section, initialCells, ocean, meadow)

	t.Run("round-trip", func(t *testing.T) {
		goDir := t.TempDir()
		goWorld := filepath.Join(goDir, "world")
		copyVerifiedNormalColdWorld(t, worldDir, goWorld, "Java edited generated biome to Go")
		control, stop := startDedicatedBiomeControl(t, jar, goDir, "mc-go", nil)
		checkRCONIPv4Reply(t, control, 91, east+meadow, "Test passed")
		checkRCONIPv4Reply(t, control, 92, west+ocean, "Test passed")
		checkRCONIPv4Reply(t, control, 93, "fillbiome 0 96 8 4 100 12 "+forest,
			"8 biome entry/entries set between 0, 96, 8 and 4, 100, 12")
		checkRCONIPv4Reply(t, control, 94, west+forest, "Test passed")
		checkRCONIPv4Reply(t, control, 95, "save-all flush", save)
		stop()
		assertNativeBiomeSection(t, goWorld, section, roundTripCells, ocean, forest, meadow)

		javaDir := t.TempDir()
		javaWorld := filepath.Join(javaDir, "world")
		copyVerifiedNormalColdWorld(t, goWorld, javaWorld, "Go edited generated biome to Java")
		control, stop = startDedicatedBiomeControl(t, jar, javaDir, "vanilla", nil)
		checkRCONIPv4Reply(t, control, 91, east+meadow, "Test passed")
		checkRCONIPv4Reply(t, control, 92, west+forest, "Test passed")
		stop()
	})

	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run("missing-biome-"+target, func(t *testing.T) {
			dir := t.TempDir()
			saved := filepath.Join(dir, "world")
			copyVerifiedNormalColdWorld(t, worldDir, saved, "generated biome fallback")
			if err := os.Rename(filepath.Join(saved, "datapacks", "biome_pin"), filepath.Join(dir, "disabled-pack")); err != nil {
				t.Fatal(err)
			}
			control, stop := startDedicatedBiomeControl(t, jar, dir, target, nil)
			checkRCONIPv4Reply(t, control, 91, east+plains, "Test passed")
			checkRCONIPv4Reply(t, control, 92, west+ocean, "Test passed")
			checkRCONIPv4Reply(t, control, 93, "setblock 1 98 1 minecraft:glass", "Changed the block at 1, 98, 1")
			checkRCONIPv4Reply(t, control, 94, "save-all flush", save)
			stop()
			assertNativeBiomeSection(t, saved, section, initialCells, ocean, plains)
		})
	}
}
