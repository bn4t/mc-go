//go:build blackbox

package blackbox

import (
	"strconv"
	"testing"
	"time"
)

func TestDedicatedForceLoadRangeParity(t *testing.T) {
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "0"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			writeForcedTerrainLevel(t, dir)
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, settings, nil)
			request := int32(81)
			check := func(command, want string) {
				t.Helper()
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 40*time.Second)
				request++
			}
			result := func(command, want string, count int) {
				t.Helper()
				check("scoreboard players set result tickets -99", "Set [tickets] for result to -99")
				check("execute store result score result tickets run "+command, want)
				check("scoreboard players get result tickets", "result has "+strconv.Itoa(count)+" [tickets]")
			}
			check("tick freeze", "The game is frozen")
			check("scoreboard objectives add tickets dummy", "Created new objective [tickets]")
			check("forceload add 1032 1032", "Marked chunk [64, 64] in minecraft:overworld to be force loaded")
			result("forceload add 1032 1032 1048 1032", "Marked chunk [65, 64] in minecraft:overworld to be force loaded", 1)
			result("forceload remove 1032 1032", "Unmarked chunk [64, 64] in minecraft:overworld for force loading", 1)
			result("forceload remove 1032 1032 1048 1032", "Unmarked chunk [65, 64] in minecraft:overworld for force loading", 1)
			result("forceload query 1048 1032", "Chunk at [65, 64] in minecraft:overworld is not marked for force loading", 0)

			result("forceload add 1032 1032 1048 1032", "Marked 2 chunks in minecraft:overworld from [64, 64] to [65, 64] to be force loaded", 2)
			result("forceload add 1032 1032 1048 1032", "No chunks were marked for force loading", 0)
			result("forceload query", "2 force loaded chunks were found in minecraft:overworld at: [64, 64], [65, 64]", 2)
			result("forceload query 1048 1032", "Chunk at [65, 64] in minecraft:overworld is marked for force loading", 1)
			result("forceload remove 1032 1032 1048 1032", "Unmarked 2 chunks in minecraft:overworld from [64, 64] to [65, 64] for force loading", 2)

			const outOfWorld = "That position is out of this world!"
			result("forceload add 30000000 0 1032 1032", outOfWorld, 0)
			result("forceload remove 0 0 30000000 0", outOfWorld, 0)
			result("forceload remove 0 -30000001 0 0", outOfWorld, 0)
			result("forceload remove -30000000 0", "No chunks were removed from force loading", 0)
			result("forceload remove 29999999 0", "No chunks were removed from force loading", 0)
			result("forceload query -30000001 0", "Chunk at [-1875001, 0] in minecraft:overworld is not marked for force loading", 0)
			result("forceload query 30000000 0", "Chunk at [1875000, 0] in minecraft:overworld is not marked for force loading", 0)
			check("forceload add 1032 1032", "Marked chunk [64, 64] in minecraft:overworld to be force loaded")
			result("forceload remove all", "Unmarked all force loaded chunks in minecraft:overworld", 0)
			result("forceload query", "No force loaded chunks were found in minecraft:overworld", 0)
			stop()
		})
	}
}
