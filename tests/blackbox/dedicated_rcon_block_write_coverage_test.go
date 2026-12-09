//go:build blackbox

package blackbox

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/world"
)

func TestDedicatedRCONBlockWriteCoverageParity(t *testing.T) {
	const unloaded = "That position is not loaded"
	const center = "execute if loaded 1032 300 1032"
	const edge = "execute if block 1064 300 1032 "
	const save = "Saving the game (this may take a moment!)Saved the game"
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "0"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			worldDir := writeForcedTerrainLevel(t, dir)
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, settings, nil)
			checkRCONIPv4Reply(t, control, 81, "tick freeze", "The game is frozen")
			checkRCONIPv4ReplyWithin(t, control, 82, "setblock 1608 300 1032 minecraft:glass", unloaded, 40*time.Second)
			checkRCONIPv4ReplyWithin(t, control, 83, "fill 1608 301 1032 1609 301 1033 minecraft:glass", unloaded, 40*time.Second)
			checkRCONIPv4ReplyWithin(t, control, 84, "forceload add 1032 1032",
				"Marked chunk [64, 64] in minecraft:overworld to be force loaded", 40*time.Second)
			waitForcedTerrain(t, control, center, edge+"minecraft:air")
			checkRCONIPv4Reply(t, control, 85, "setblock 1064 300 1032 minecraft:stone", "Changed the block at 1064, 300, 1032")
			checkRCONIPv4Reply(t, control, 86, "setblock 1080 300 1032 minecraft:glass", unloaded)
			checkRCONIPv4Reply(t, control, 87, "fill 1064 300 1032 1080 300 1032 minecraft:diamond_block", unloaded)
			checkRCONIPv4Reply(t, control, 88, "fill 1080 300 1032 1064 300 1032 minecraft:diamond_block", unloaded)
			checkRCONIPv4Reply(t, control, 89, edge+"minecraft:stone", "Test passed")
			checkRCONIPv4Reply(t, control, 90, "fill 1064 301 1032 1065 301 1033 minecraft:glass", "Successfully filled 4 block(s)")
			checkRCONIPv4Reply(t, control, 91, "execute if block 1065 301 1033 minecraft:glass", "Test passed")

			checkRCONIPv4Reply(t, control, 92, "forceload remove 1032 1032", "Unmarked chunk [64, 64] in minecraft:overworld for force loading")
			checkRCONIPv4Reply(t, control, 93, "setblock 1064 300 1032 minecraft:glass", "Changed the block at 1064, 300, 1032")
			checkRCONIPv4Reply(t, control, 94, "tick unfreeze", "The game is running normally")
			waitForcedTerrainReply(t, control, 95, edge+"minecraft:glass", unloaded)
			checkRCONIPv4Reply(t, control, 96, "setblock 1064 300 1032 minecraft:stone", unloaded)
			checkRCONIPv4ReplyWithin(t, control, 97, "save-all flush", save, 40*time.Second)
			stop()

			region := filepath.Join(world.DimensionDir(worldDir, "minecraft:overworld"), "region", "r.3.2.mca")
			if _, err := os.Stat(region); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("cold write region %s exists or could not be checked: %v", region, err)
			}
		})
	}
}
