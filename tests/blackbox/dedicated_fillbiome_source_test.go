//go:build blackbox

package blackbox

import (
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/world"
)

func TestDedicatedFillBiomeSourceParity(t *testing.T) {
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "0"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			preset := world.DefaultFlatPreset()
			preset.Biome = "minecraft:plains"
			if err := world.WriteLevel(world.LevelData{
				Dir: filepath.Join(dir, "world"), LevelName: "world", Generator: "flat", Flat: preset,
				Seed: 12345, Spawn: [3]int{8, -60, 8},
			}); err != nil {
				t.Fatal(err)
			}
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, settings, nil)
			request := int32(81)
			check := func(command, want string) {
				t.Helper()
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 40*time.Second)
				request++
			}
			check("forceload add 0 0", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
			waitForcedTerrainReply(t, control, 170, "execute if loaded 8 -59 8", "Test passed")
			check("tick freeze", "The game is frozen")
			check("setworldspawn 8 -60 8", "Set the world spawn point to 8, -60, 8 [0.0, 0.0] in minecraft:overworld")
			check("execute if biome 10 -58 10 minecraft:plains", "Test passed")
			const one = "1 biome entry/entries set between 8, -60, 8 and 8, -60, 8"
			check("fillbiome ~ ~ ~ ~ ~ ~ minecraft:desert", one)
			check("execute if biome 10 -58 10 minecraft:desert", "Test passed")
			check("execute if biome 2 -58 2 minecraft:plains", "Test passed")
			check("execute positioned 11.75 -57.75 11.75 run fillbiome ~-.5 ~-.5 ~-.5 ~.5 ~1.75 ~.5 minecraft:badlands",
				"8 biome entry/entries set between 8, -60, 8 and 12, -56, 12")
			check("execute if biome 10 -58 10 minecraft:badlands if biome 14 -54 14 minecraft:badlands", "Test passed")
			check("execute if biome 2 -58 2 minecraft:plains", "Test passed")
			check("fillbiome ^-.5 ^.25 ^-.5 ^.5 ^.25 ^.5 minecraft:savanna", "4 biome entry/entries set between 4, -60, 4 and 8, -60, 8")
			check("execute if biome 6 -58 6 minecraft:savanna if biome 10 -58 10 minecraft:savanna", "Test passed")

			check("scoreboard objectives add biomes dummy", "Created new objective [biomes]")
			check("scoreboard players set result biomes -99", "Set [biomes] for result to -99")
			const store = "execute store result score result biomes run "
			const get = "scoreboard players get result biomes"
			check(store+"fillbiome 8 -60 8 8 -60 8 minecraft:forest", one)
			check(get, "result has 1 [biomes]")
			check(store+"fillbiome 8 -60 8 8 -60 8 minecraft:forest replace minecraft:desert", "0 biome entry/entries set between 8, -60, 8 and 8, -60, 8")
			check(get, "result has 0 [biomes]")
			check("scoreboard players set result biomes -99", "Set [biomes] for result to -99")
			check(store+"fillbiome 8 -60 8 8.0 -60 8 minecraft:forest", "Invalid integer '8.0'...e 8 -60 8 8.0 -60 8 minecraft:forest<--[HERE]")
			check(get, "result has -99 [biomes]")
			check(store+"fillbiome 8 -60 8 8 320 8 minecraft:forest", "That position is out of this world!")
			check(get, "result has 0 [biomes]")
			check("fillbiome 8 -60 8 ~1e0 ~ ~ minecraft:desert", "Incomplete (expected 3 coordinates)...e 8 -60 8 ~1e0 ~ ~ minecraft:desert<--[HERE]")
			check("fillbiome 8 -60 8 8 -60 ~1e0 minecraft:desert", "Expected whitespace to end one argument, but found trailing data...8 8 -60 ~1e0 minecraft:desert<--[HERE]")
			check("fillbiome 8 -60 8 ~ ~ ^ minecraft:desert", "Cannot mix world & local coordinates (everything must either use ^ or not)...-60 8 ~ ~ ^ minecraft:desert<--[HERE]")

			check("execute in minecraft:the_nether run forceload add 8 8", "Marked chunk [0, 0] in minecraft:the_nether to be force loaded")
			waitForcedTerrainReply(t, control, 171, "execute in minecraft:the_nether if loaded 8 135 8", "Test passed")
			check("execute in minecraft:the_nether positioned 8.75 133.25 8.75 run fillbiome ~-.5 ~-.5 ~-.5 ~3.5 ~.75 ~3.5 minecraft:badlands",
				"4 biome entry/entries set between 8, 132, 8 and 12, 132, 12")
			check("execute in minecraft:the_nether if biome 10 134 10 minecraft:badlands if biome 14 134 14 minecraft:badlands", "Test passed")
			check("execute unless biome 14 134 14 minecraft:badlands", "Test passed")
			check("save-all flush", "Saving the game (this may take a moment!)Saved the game")
			stop()

			root := filepath.Join(dir, "world")
			checkSavedFillBiomeCells(t, root, "minecraft:overworld", -64, 384, map[[3]int]string{
				{0, -60, 0}: "plains", {4, -60, 4}: "savanna", {8, -60, 8}: "forest", {12, -56, 12}: "badlands",
			})
			checkSavedFillBiomeCells(t, root, "minecraft:the_nether", 0, 256, map[[3]int]string{
				{8, 132, 8}: "badlands", {12, 132, 12}: "badlands",
			})
		})
	}
}

func checkSavedFillBiomeCells(t *testing.T, root, dimension string, minY, height int32, want map[[3]int]string) {
	t.Helper()
	region := filepath.Join(world.DimensionDir(root, dimension), "region")
	biomes := savedBiomes(readSavedChunk(t, region, 0, 0, minY, height).raw, minY, height)
	for cell, name := range want {
		index := ((cell[1]-int(minY))/4*4+cell[2]/4)*4 + cell[0]/4
		if got := biomes[index]; got != name {
			t.Errorf("saved %s biome at %v = %q, want %q", dimension, cell, got, name)
		}
	}
}
