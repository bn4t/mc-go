//go:build blackbox

package blackbox

import (
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/world"
)

func TestDedicatedCloneSourceParity(t *testing.T) {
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
			check("forceload add 0 0", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
			waitForcedTerrainReply(t, control, 170, "execute if loaded 8 -59 8", "Test passed")
			check("tick freeze", "The game is frozen")
			check("setworldspawn 8 -60 8", "Set the world spawn point to 8, -60, 8 [0.0, 0.0] in minecraft:overworld")
			check("setblock 6 -59 7 minecraft:glass", "Changed the block at 6, -59, 7")
			check("setblock 7 -59 7 minecraft:emerald_block", "Changed the block at 7, -59, 7")
			check("setblock 6 -60 7 minecraft:gold_block", "Changed the block at 6, -60, 7")

			const cloned = "Successfully cloned 2 block(s)"
			check("clone ~-2 ~1 ~-1 ~-1 ~1 ~-1 ~4 ~1 ~-1", cloned)
			check("execute if block 12 -59 7 minecraft:glass if block 13 -59 7 minecraft:emerald_block", "Test passed")
			check("execute positioned 7.75 -58.75 8.25 run clone ~-1.5 ~-.1 ~-1 ~-.25 ~-.1 ~-1 ~3.5 ~-.1 ~2.75", cloned)
			check("execute if block 11 -59 11 minecraft:glass if block 12 -59 11 minecraft:emerald_block", "Test passed")
			check("clone ^-1.5 ^1.25 ^-.5 ^-.5 ^1.25 ^-.5 ^5.5 ^1.25 ^.5", cloned)
			check("execute if block 13 -59 8 minecraft:glass if block 14 -59 8 minecraft:emerald_block", "Test passed")

			const bounds = "clone 6 -59 7 7 -59 7 "
			const invalidInt = "Invalid integer '4.0'...7 7 -59 7 4.0 -59 8<--[HERE]"
			check(bounds+"4.0 -59 8", invalidInt)
			check(bounds+"~1e0 ~ ~", "Incomplete (expected 3 coordinates)...7 7 -59 7 ~1e0 ~ ~<--[HERE]")
			check(bounds+"4 -59 ~1e0", "Expected whitespace to end one argument, but found trailing data...7 4 -59 ~1e0<--[HERE]")
			check(bounds+"~ ~ ^", "Cannot mix world & local coordinates (everything must either use ^ or not)...-59 7 ~ ~ ^<--[HERE]")

			check("scoreboard objectives add copies dummy", "Created new objective [copies]")
			check("scoreboard players set result copies -99", "Set [copies] for result to -99")
			const store = "execute store result score result copies run "
			const get = "scoreboard players get result copies"
			check(store+bounds+"12 -59 7", cloned)
			check(get, "result has 2 [copies]")
			check(store+bounds+"6 -59 7", "The source and destination areas cannot overlap")
			check(get, "result has 0 [copies]")
			check("scoreboard players set result copies -99", "Set [copies] for result to -99")
			check(store+bounds+"4.0 -59 8", invalidInt)
			check(get, "result has -99 [copies]")
			check(store+bounds+"4 320 8", "That position is out of this world!")
			check(get, "result has 0 [copies]")

			check("execute in minecraft:the_nether run forceload add 8 8", "Marked chunk [0, 0] in minecraft:the_nether to be force loaded")
			waitForcedTerrainReply(t, control, 171, "execute in minecraft:the_nether if loaded 8 135 8", "Test passed")
			check("execute positioned 7.75 -58.75 8.25 run clone from minecraft:overworld ~-1.5 ~-.1 ~-1 ~-.25 ~-.1 ~-1 to minecraft:the_nether ~3.5 ~193.9 ~2.75", cloned)
			check("execute in minecraft:the_nether if block 11 135 11 minecraft:glass if block 12 135 11 minecraft:emerald_block", "Test passed")
			check("execute if block 11 135 11 minecraft:air if block 12 135 11 minecraft:air", "Test passed")
			check("save-all flush", "Saving the game (this may take a moment!)Saved the game")
			stop()

			root := filepath.Join(dir, "world")
			overworld := readSavedChunk(t, filepath.Join(world.DimensionDir(root, "minecraft:overworld"), "region"), 0, 0, -64, 384)
			nether := readSavedChunk(t, filepath.Join(world.DimensionDir(root, "minecraft:the_nether"), "region"), 0, 0, 0, 256)
			for _, tc := range []struct {
				name  string
				chunk savedChunk
				minY  int
				y, z  int
				x     int
			}{
				{"relative", overworld, -64, -59, 7, 12},
				{"positioned", overworld, -64, -59, 11, 11},
				{"local", overworld, -64, -59, 8, 13},
				{"nether", nether, 0, 135, 11, 11},
			} {
				index := ((tc.y-tc.minY)*16+tc.z)*16 + tc.x
				if glass, emerald := tc.chunk.blocks[index], tc.chunk.blocks[index+1]; glass != "glass" || emerald != "emerald_block" {
					t.Errorf("%s saved clone = %q, %q, want glass and emerald_block", tc.name, glass, emerald)
				}
			}
		})
	}
}
