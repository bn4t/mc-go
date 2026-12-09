//go:build blackbox

package blackbox

import (
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/world"
)

func TestDedicatedExecuteDecimalBlockPositionsParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			preset := world.DefaultFlatPreset()
			preset.Biome = "minecraft:plains"
			if err := world.WriteLevel(world.LevelData{
				Dir: filepath.Join(dir, "world"), LevelName: "world", Generator: "flat", Flat: preset, Seed: 12345,
				Spawn: [3]int{8, -60, 8},
			}); err != nil {
				t.Fatal(err)
			}
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, map[string]string{"pause-when-empty-seconds": "0"}, nil)
			request := int32(81)
			check := func(command, want string) {
				t.Helper()
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 40*time.Second)
				request++
			}
			check("forceload add 0 0", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
			waitForcedTerrainReply(t, control, 170, "execute if loaded 8 -59 8", "Test passed")
			check("tick freeze", "The game is frozen")
			check("setblock 6 -59 7 minecraft:glass", "Changed the block at 6, -59, 7")
			check("setblock 6 -60 7 minecraft:gold_block", "Changed the block at 6, -60, 7")
			check("setblock 9 -59 7 minecraft:glass", "Changed the block at 9, -59, 7")
			check(`setblock 7 -59 7 minecraft:chest{Items:[{Slot:0b,id:"minecraft:diamond",count:2}]}`, "Changed the block at 7, -59, 7")

			const positioned = "execute positioned 7.75 -58.75 8.25 "
			check(positioned+"if block ~-1.5 ~-.1 ~-1 minecraft:glass", "Test passed")
			check(positioned+"unless block ~-1.5 ~-.1 ~-1 minecraft:gold_block", "Test passed")
			check(positioned+"if blocks ~-1.5 ~-.1 ~-1 ~-1.5 ~-.1 ~-1 ~1.5 ~-.1 ~-1 all", "Test passed. Count: 1")
			check(positioned+"if loaded ~-1.5 ~-.1 ~-1", "Test passed")
			check("execute positioned 10.25 -57.75 10.25 if biome ~-.25 ~-.25 ~-.25 minecraft:plains", "Test passed")

			check("scoreboard objectives add position dummy", "Created new objective [position]")
			check("scoreboard players set count position 2", "Set [position] for count to 2")
			check(positioned+"if data block ~-.5 ~-.1 ~-1 Items[0] run scoreboard players set data position 8", "Set [position] for data to 8")
			check(positioned+"if items block ~-.5 ~-.1 ~-1 container.* minecraft:diamond run scoreboard players set items position 9", "Set [position] for items to 9")
			check(positioned+"store result block ~-.5 ~-.1 ~-1 Items[0].count int 2 run scoreboard players get count position", "count has 2 [position]")
			check("data get block 7 -59 7 Items[0].count", "7, -59, 7 has the following block data: 4")

			check("execute if block ~1e0 ~ ~ minecraft:glass", "Incomplete (expected 3 coordinates)... if block ~1e0 ~ ~ minecraft:glass<--[HERE]")
			check("execute if block 6 -59 ~1e0 minecraft:glass", "Expected whitespace to end one argument, but found trailing data...k 6 -59 ~1e0 minecraft:glass<--[HERE]")
			check("execute if block 6.0 -59 7 minecraft:glass", "Invalid integer '6.0'... if block 6.0 -59 7 minecraft:glass<--[HERE]")
			check("execute if block ~ ~ ^ minecraft:glass", "Cannot mix world & local coordinates (everything must either use ^ or not)...block ~ ~ ^ minecraft:glass<--[HERE]")
			stop()
		})
	}
}
