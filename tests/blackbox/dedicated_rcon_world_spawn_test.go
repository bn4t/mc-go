//go:build blackbox

package blackbox

import (
	"path/filepath"
	"testing"
	"time"
)

func TestDedicatedRCONWorldSpawnParity(t *testing.T) {
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "0"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, settings, nil)
			request := int32(81)
			check := func(command, want string) {
				t.Helper()
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 40*time.Second)
				request++
			}
			const feedback = "Set the world spawn point to "
			const overworld = " in minecraft:overworld"
			check("setworldspawn 8 -60 4 19 25", feedback+"8, -60, 4 [19.0, 25.0]"+overworld)
			check("setworldspawn ~2 ~ ~-3 ~ ~", feedback+"10, -60, 1 [0.0, 0.0]"+overworld)
			check("execute positioned 12.75 -59.25 1.25 rotated 35 -10 run setworldspawn ~-3 ~2 ~2 ~10 ~5", feedback+"9, -58, 3 [45.0, -5.0]"+overworld)
			check("execute positioned 7.9 -60 3.25 rotated 90 30 run setworldspawn", feedback+"7, -60, 3 [0.0, 0.0]"+overworld)
			check("setworldspawn", feedback+"7, -60, 3 [0.0, 0.0]"+overworld)
			check("execute positioned 8 -60 8 rotated 90 0 run setworldspawn ^ ^ ^4 ~ ~", feedback+"4, -60, 8 [90.0, 0.0]"+overworld)
			check("scoreboard objectives add spawn_probe dummy", "Created new objective [spawn_probe]")
			check("scoreboard players set result spawn_probe -99", "Set [spawn_probe] for result to -99")
			check("execute store result score result spawn_probe run setworldspawn 12 -60 20 50 -25", feedback+"12, -60, 20 [50.0, -25.0]"+overworld)
			check("scoreboard players get result spawn_probe", "result has 1 [spawn_probe]")

			worldDir := filepath.Join(dir, "world")
			const flushed = "Saving the game (this may take a moment!)Saved the game"
			check("execute in minecraft:the_nether run setworldspawn 4 135 -6 20 30", feedback+"4, 135, -6 [20.0, 30.0] in minecraft:the_nether")
			check("save-all flush", flushed)
			checkSavedWorldSpawn(t, worldDir, savedWorldSpawn{dimension: "minecraft:the_nether", pos: [3]int32{4, 135, -6}, yaw: 20, pitch: 30})
			check("execute if dimension minecraft:the_nether", "Test failed")
			check("execute if dimension minecraft:overworld", "Test passed")
			check("setworldspawn ~2 ~ ~3 ~ ~", feedback+"6, 135, -3 [0.0, 0.0]"+overworld)
			check("save-all flush", flushed)
			checkSavedWorldSpawn(t, worldDir, savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{6, 135, -3}})

			check("setworldspawn 8 -60 4 180 200", feedback+"8, -60, 4 [-180.0, 90.0]"+overworld)
			check("setworldspawn 8 -60 4 -360 -200", feedback+"8, -60, 4 [-0.0, -90.0]"+overworld)
			check("execute rotated 170 85 run setworldspawn ~ ~ ~ ~15 ~20", feedback+"8, -60, 4 [-175.0, 90.0]"+overworld)
			check("scoreboard players set result spawn_probe -99", "Set [spawn_probe] for result to -99")
			check("execute store result score result spawn_probe run setworldspawn 30000000 -60 0", "That position is outside the allowed boundaries.")
			check("scoreboard players get result spawn_probe", "result has 0 [spawn_probe]")
			check("save-all flush", flushed)
			checkSavedWorldSpawn(t, worldDir, savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{8, -60, 4}, yaw: -175, pitch: 90})

			check("execute positioned -12.25 -59.25 -1.25 run setworldspawn ~-.5 ~.25 ~.25", feedback+"-13, -59, -1 [0.0, 0.0]"+overworld)
			check("execute positioned 12.75 -59.25 -1.25 run setworldspawn ~.5 ~-.8 ~-.8 .5 -.5", feedback+"13, -61, -3 [0.5, -0.5]"+overworld)
			const separator = "Expected whitespace to end one argument, but found trailing data"
			for _, tc := range []struct{ input, message string }{
				{"+8 -60 4", "Expected integer...orldspawn +8 -60 4"},
				{"8.0 -60 4", "Invalid integer '8.0'...orldspawn 8.0 -60 4"},
				{"~+1 ~ ~", "Expected double...rldspawn ~+1 ~ ~"},
				{"8 ~1e0 4", "Incomplete (expected 3 coordinates)...orldspawn 8 ~1e0 4"},
				{"8 -60 ~1e0", separator + "...n 8 -60 ~1e0"},
				{"8 -60 4 NaN 25", "Expected double...n 8 -60 4 NaN 25"},
				{"8 -60 4 30 Infinity", "Expected double... -60 4 30 Infinity"},
				{"8 -60 4 ~+2 3", "Expected double... 8 -60 4 ~+2 3"},
				{"8 -60 4 3e1 25", "Incomplete (expected 2 coordinates)...n 8 -60 4 3e1 25"},
				{"8 -60 4 30 2e1", separator + "...-60 4 30 2e1"},
				{"8 -60 4 1.2.3 25", "Invalid double '1.2.3'...n 8 -60 4 1.2.3 25"},
			} {
				check("setworldspawn "+tc.input, tc.message+"<--[HERE]")
			}
			check("save-all flush", flushed)
			checkSavedWorldSpawn(t, worldDir, savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{13, -61, -3}, yaw: .5, pitch: -.5})
			stop()
		})
	}
}
