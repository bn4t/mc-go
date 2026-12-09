//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedAirBlockEditParity(t *testing.T) {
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
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 30*time.Second)
				request++
			}

			// Keep a non-air state in the section so its air variants are readable.
			check("setblock 1066 302 1032 minecraft:glass", "Changed the block at 1066, 302, 1032")
			check("setblock 1064 302 1032 minecraft:stone", "Changed the block at 1064, 302, 1032")
			check("setblock 1065 302 1032 minecraft:stone", "Changed the block at 1065, 302, 1032")
			check("setblock 1064 302 1032 minecraft:cave_air", "Changed the block at 1064, 302, 1032")
			check("setblock 1065 302 1032 minecraft:void_air", "Changed the block at 1065, 302, 1032")
			check("execute if block 1064 302 1032 minecraft:cave_air", "Test passed")
			check("execute if block 1065 302 1032 minecraft:void_air", "Test passed")
			check("setblock 1096 302 1032 minecraft:stone", "Changed the block at 1096, 302, 1032")
			check("setblock 1097 302 1032 minecraft:diamond_block", "Changed the block at 1097, 302, 1032")
			check("clone 1064 302 1032 1066 302 1032 1096 302 1032 masked", "Successfully cloned 1 block(s)")
			check("execute if block 1096 302 1032 minecraft:stone", "Test passed")
			check("execute if block 1097 302 1032 minecraft:diamond_block", "Test passed")
			check("execute if block 1098 302 1032 minecraft:glass", "Test passed")
			check("clone 1064 302 1032 1065 302 1032 1096 302 1032 strict masked move", "No blocks were cloned")
			check("execute if block 1064 302 1032 minecraft:cave_air", "Test passed")
			check("execute if block 1065 302 1032 minecraft:void_air", "Test passed")

			check("fill 1064 302 1032 1066 302 1032 minecraft:gold_block keep", "Successfully filled 2 block(s)")
			check("execute if block 1064 302 1032 minecraft:gold_block", "Test passed")
			check("execute if block 1065 302 1032 minecraft:gold_block", "Test passed")
			check("execute if block 1066 302 1032 minecraft:glass", "Test passed")
			stop()
		})
	}
}
