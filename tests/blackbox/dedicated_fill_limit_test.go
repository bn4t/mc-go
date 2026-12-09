//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedFillLimitParity(t *testing.T) {
	const fill = "fill 1064 302 1032 1066 302 1032 minecraft:glass"
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "0"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			writeForcedTerrainLevel(t, dir)
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, settings, nil)
			checkRCONIPv4Reply(t, control, 81, "tick freeze", "The game is frozen")
			forceDedicatedCommandEndpoints(t, control)
			checkRCONIPv4Reply(t, control, 86, "gamerule max_block_modifications 2", "Gamerule max_block_modifications is now set to: 2")
			checkRCONIPv4Reply(t, control, 87, fill, "Too many blocks in the specified area (maximum 2, but specified 3)")
			checkRCONIPv4Reply(t, control, 88, "execute if block 1064 302 1032 minecraft:air", "Test passed")
			checkRCONIPv4Reply(t, control, 89, "fill 1064 302 1032 1080 302 1032 minecraft:glass", "That position is not loaded")
			checkRCONIPv4Reply(t, control, 90, "gamerule max_block_modifications 3", "Gamerule max_block_modifications is now set to: 3")
			checkRCONIPv4Reply(t, control, 91, fill, "Successfully filled 3 block(s)")
			checkRCONIPv4Reply(t, control, 92, "execute if block 1066 302 1032 minecraft:glass", "Test passed")

			waitForcedTerrainReply(t, control, 93, "execute if block 1000 280 1024 minecraft:air", "Test passed")
			waitForcedTerrainReply(t, control, 94, "execute if block 1040 319 1043 minecraft:air", "Test passed")
			checkRCONIPv4Reply(t, control, 95, "gamerule max_block_modifications 32800", "Gamerule max_block_modifications is now set to: 32800")
			checkRCONIPv4ReplyWithin(t, control, 96, "fill 1000 280 1024 1040 319 1043 minecraft:glass replace minecraft:gold_block",
				"No blocks were filled", 30*time.Second)
			checkRCONIPv4Reply(t, control, 97, "execute if block 1000 280 1024 minecraft:air", "Test passed")
			stop()
		})
	}
}
