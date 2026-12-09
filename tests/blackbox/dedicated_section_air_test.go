//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedSectionAirReadParity(t *testing.T) {
	const (
		cave       = "execute if block 1000 312 1032 "
		void       = "execute if block 1002 312 1032 "
		warmColumn = "execute if block 1004 312 1032 minecraft:air"
	)
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "0"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			writeForcedTerrainLevel(t, dir)
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, settings, nil)
			checkRCONIPv4Reply(t, control, 81, "tick freeze", "The game is frozen")
			checkRCONIPv4ReplyWithin(t, control, 82, "forceload add 1032 1032", "Marked chunk [64, 64] in minecraft:overworld to be force loaded", 40*time.Second)
			waitForcedTerrainReply(t, control, 83, warmColumn, "Test passed")
			request := int32(84)
			check := func(command, want string) {
				t.Helper()
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 40*time.Second)
				request++
			}
			check("setblock 1000 312 1032 minecraft:stone", "Changed the block at 1000, 312, 1032")
			check("setblock 1000 312 1032 minecraft:cave_air", "Changed the block at 1000, 312, 1032")
			check("setblock 1002 312 1032 minecraft:stone", "Changed the block at 1002, 312, 1032")
			check("setblock 1002 312 1032 minecraft:void_air", "Changed the block at 1002, 312, 1032")

			check(cave+"minecraft:air", "Test passed")
			check(void+"minecraft:air", "Test passed")
			check("setblock 1001 300 1032 minecraft:glass", "Changed the block at 1001, 300, 1032")
			check(cave+"minecraft:cave_air", "Test failed")
			check("setblock 1001 316 1032 minecraft:water", "Changed the block at 1001, 316, 1032")
			check(cave+"minecraft:cave_air", "Test passed")
			check(void+"minecraft:void_air", "Test passed")
			check("setblock 1001 316 1032 minecraft:air", "Changed the block at 1001, 316, 1032")
			check(cave+"minecraft:cave_air", "Test failed")
			check(void+"minecraft:void_air", "Test failed")
			check("save-all flush", "Saving the game (this may take a moment!)Saved the game")
			stop()

			control, stop = startDedicatedWorldRCON(t, jar, dir, target, settings, nil)
			check("tick freeze", "The game is frozen")
			waitForcedTerrainReply(t, control, 150, warmColumn, "Test passed")
			check(cave+"minecraft:air", "Test passed")
			check(void+"minecraft:air", "Test passed")
			check("setblock 1001 316 1032 minecraft:glass", "Changed the block at 1001, 316, 1032")
			check(cave+"minecraft:cave_air", "Test passed")
			check(void+"minecraft:void_air", "Test passed")
			stop()
		})
	}
}

func TestDedicatedSectionAirPlacementParity(t *testing.T) {
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "0"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			writeForcedTerrainLevel(t, dir)
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, settings, nil)
			checkRCONIPv4Reply(t, control, 81, "tick freeze", "The game is frozen")
			checkRCONIPv4ReplyWithin(t, control, 82, "forceload add 1032 1032", "Marked chunk [64, 64] in minecraft:overworld to be force loaded", 40*time.Second)
			waitForcedTerrainReply(t, control, 83, "execute if block 1017 310 1032 minecraft:air", "Test passed")
			request := int32(84)
			check := func(command, want string) {
				t.Helper()
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 40*time.Second)
				request++
			}

			check("setblock 1017 310 1032 minecraft:cave_air", "Could not set the block")
			check("setblock 1018 310 1032 minecraft:void_air strict", "Could not set the block")
			check("fill 1019 310 1032 1020 310 1032 minecraft:cave_air", "No blocks were filled")
			check("fill 1021 310 1032 1022 310 1032 minecraft:void_air strict", "No blocks were filled")
			check("setblock 1023 310 1032 minecraft:glass", "Changed the block at 1023, 310, 1032")
			check("execute if block 1017 310 1032 minecraft:air", "Test passed")
			check("execute if block 1018 310 1032 minecraft:air", "Test passed")
			check("execute if block 1019 310 1032 minecraft:air", "Test passed")
			check("execute if block 1021 310 1032 minecraft:air", "Test passed")
			check("setblock 1017 310 1032 minecraft:cave_air", "Changed the block at 1017, 310, 1032")
			check("setblock 1018 310 1032 minecraft:void_air strict", "Changed the block at 1018, 310, 1032")
			check("fill 1019 310 1032 1020 310 1032 minecraft:cave_air", "Successfully filled 2 block(s)")
			check("fill 1021 310 1032 1022 310 1032 minecraft:void_air strict", "Successfully filled 2 block(s)")
			check("setblock 1023 310 1032 minecraft:air", "Changed the block at 1023, 310, 1032")
			check("setblock 1017 310 1032 minecraft:air", "Could not set the block")
			check("fill 1018 310 1032 1022 310 1032 minecraft:air", "No blocks were filled")
			check("setblock 1023 310 1032 minecraft:glass", "Changed the block at 1023, 310, 1032")
			check("execute if block 1017 310 1032 minecraft:cave_air", "Test passed")
			check("execute if block 1018 310 1032 minecraft:void_air", "Test passed")
			check("execute if block 1019 310 1032 minecraft:cave_air", "Test passed")
			check("execute if block 1021 310 1032 minecraft:void_air", "Test passed")

			check("setblock 1016 292 1033 minecraft:glass", "Changed the block at 1016, 292, 1033")
			check("fill 1016 292 1032 1017 292 1033 minecraft:cave_air strict", "Successfully filled 3 block(s)")
			check("setblock 1023 292 1032 minecraft:glass", "Changed the block at 1023, 292, 1032")
			check("execute if block 1016 292 1032 minecraft:cave_air", "Test passed")
			check("execute if block 1017 292 1032 minecraft:cave_air", "Test passed")
			check("execute if block 1016 292 1033 minecraft:cave_air", "Test passed")
			check("execute if block 1017 292 1033 minecraft:air", "Test passed")

			check("fill 1016 276 1032 1016 276 1032 minecraft:void_air destroy", "No blocks were filled")
			check("setblock 1016 277 1032 minecraft:glass", "Changed the block at 1016, 277, 1032")
			check("fill 1016 276 1032 1016 277 1033 minecraft:void_air destroy", "Successfully filled 2 block(s)")
			check("setblock 1016 277 1032 minecraft:glass", "Changed the block at 1016, 277, 1032")
			check("fill 1016 276 1032 1016 277 1033 minecraft:cave_air strict", "Successfully filled 2 block(s)")
			check("setblock 1023 276 1032 minecraft:glass", "Changed the block at 1023, 276, 1032")
			check("execute if block 1016 276 1032 minecraft:cave_air", "Test passed")
			check("execute if block 1016 277 1032 minecraft:cave_air", "Test passed")
			check("execute if block 1016 276 1033 minecraft:air", "Test passed")
			check("execute if block 1016 277 1033 minecraft:air", "Test passed")
			stop()
		})
	}
}
