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
