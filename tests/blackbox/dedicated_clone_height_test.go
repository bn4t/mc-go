//go:build blackbox

package blackbox

import (
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestDedicatedCloneHeightParity(t *testing.T) {
	const source = "clone 1064 302 1032 1064 304 1032 "
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "0"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			writeForcedTerrainLevel(t, dir)
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, settings, nil)
			checkRCONIPv4Reply(t, control, 81, "tick freeze", "The game is frozen")
			forceDedicatedCommandEndpoints(t, control)
			request := int32(86)
			check := func(command, want string) {
				t.Helper()
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 40*time.Second)
				request++
			}

			check("setblock 1064 302 1032 minecraft:glass", "Changed the block at 1064, 302, 1032")
			check("setblock 1064 303 1032 minecraft:diamond_block", "Changed the block at 1064, 303, 1032")
			check("setblock 1064 304 1032 minecraft:gold_block", "Changed the block at 1064, 304, 1032")
			check(source+"1096 318 1032", "Successfully cloned 2 block(s)")
			check("execute if block 1096 318 1032 minecraft:glass", "Test passed")
			check("execute if block 1096 319 1032 minecraft:diamond_block", "Test passed")
			check("execute if block 1064 304 1032 minecraft:gold_block", "Test passed")
			check(source+"1097 318 1032 strict", "Successfully cloned 2 block(s)")
			check("execute if block 1097 318 1032 minecraft:glass", "Test passed")
			check("execute if block 1097 319 1032 minecraft:diamond_block", "Test passed")
			check(source+"1097 318 1032 strict", "Successfully cloned 2 block(s)")
			check("execute in minecraft:the_nether run forceload add 1096 1032",
				"Marked chunk [68, 64] in minecraft:the_nether to be force loaded")
			waitForcedTerrainReply(t, control, 150, "execute in minecraft:the_nether if block 1096 255 1032 minecraft:air", "Test passed")
			const acrossDimensions = "clone from minecraft:overworld 1064 302 1032 1064 303 1032 to minecraft:the_nether "
			check(acrossDimensions+"1096 255 1032", "Successfully cloned 1 block(s)")
			check("execute in minecraft:the_nether if block 1096 255 1032 minecraft:glass", "Test passed")
			check(acrossDimensions+"1096 256 1032", "That position is out of this world!")
			check(source+"1098 319 1032 filtered minecraft:gold_block", "No blocks were cloned")
			check("execute if block 1064 304 1032 minecraft:gold_block", "Test passed")
			check(source+"1098 319 1032 filtered minecraft:gold_block move", "No blocks were cloned")
			check("execute if block 1064 304 1032 minecraft:air", "Test passed")
			check("execute if block 1064 302 1032 minecraft:glass", "Test passed")
			check(source+"1099 319 1032 replace move", "Successfully cloned 1 block(s)")
			check("execute if block 1099 319 1032 minecraft:glass", "Test passed")
			check("execute if block 1064 302 1032 minecraft:air", "Test passed")
			check("execute if block 1064 303 1032 minecraft:air", "Test passed")
			check("clone 1096 318 1032 1096 319 1032 1100 320 1032", "That position is out of this world!")

			check(`setblock 1065 302 1032 minecraft:chest{Items:[{Slot:0b,id:"minecraft:apple",count:3}]}`,
				"Changed the block at 1065, 302, 1032")
			check(`setblock 1065 303 1032 minecraft:chest{Items:[{Slot:0b,id:"minecraft:bread",count:2}]}`,
				"Changed the block at 1065, 303, 1032")
			check("clone 1065 302 1032 1065 303 1032 1100 319 1032 strict replace move", "Successfully cloned 1 block(s)")
			check("data get block 1100 319 1032 Items[0].count", "1100, 319, 1032 has the following block data: 3")
			check("execute if block 1065 302 1032 minecraft:air", "Test passed")
			check("execute if block 1065 303 1032 minecraft:air", "Test passed")
			check("setblock 1066 302 1032 minecraft:observer[facing=east]", "Changed the block at 1066, 302, 1032")
			check("setblock 1066 304 1032 minecraft:observer[facing=east]", "Changed the block at 1066, 304, 1032")
			check("setblock 1067 302 1032 minecraft:stone", "Changed the block at 1067, 302, 1032")
			check("setblock 1067 304 1032 minecraft:stone", "Changed the block at 1067, 304, 1032")
			check("clone 1066 301 1032 1066 304 1032 1101 318 1032 strict", "Successfully cloned 2 block(s)")
			check("save-all flush", "Saving the game (this may take a moment!)Saved the game")
			stop()
			assertDedicatedCloneHeightSavedTicks(t, dir)
		})
	}
}

func assertDedicatedCloneHeightSavedTicks(t *testing.T, dir string) {
	t.Helper()
	dimension := world.DimensionDir(filepath.Join(dir, "world"), "minecraft:overworld")
	chunks, err := world.ReadRegionFile(filepath.Join(dimension, "region", "r.2.2.mca"))
	if err != nil {
		t.Fatal(err)
	}
	ticks, _ := chunks[[2]int32{4, 0}]["block_ticks"].(nbt.List)
	found := make(map[int32]int)
	for _, tick := range ticks.Items {
		entry, _ := tick.(map[string]any)
		if entry["i"] == "minecraft:observer" && entry["x"] == int32(1101) && entry["z"] == int32(1032) {
			if entry["t"] != int32(2) || entry["p"] != int32(0) {
				t.Fatalf("copied observer tick has incorrect deadline or priority: %v", entry)
			}
			y, _ := entry["y"].(int32)
			found[y]++
		}
	}
	if len(found) != 2 || found[319] != 1 || found[321] != 1 {
		t.Fatalf("observer ticks at clone destination = %v, want one at 319 and one at 321", found)
	}
}
