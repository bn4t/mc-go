//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedDataBlockPositionsParity(t *testing.T) {
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "0"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			control, stop := startDedicatedWorldRCON(t, jar, t.TempDir(), target, settings, nil)
			request := int32(81)
			check := func(command, want string) {
				t.Helper()
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 40*time.Second)
				request++
			}
			check("forceload add 0 0", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
			waitForcedTerrainReply(t, control, 170, "execute if loaded 8 -59 8", "Test passed")
			check("tick freeze", "The game is frozen")
			check(`setblock 7 -59 7 minecraft:chest{Items:[{Slot:0b,id:"minecraft:stick",count:2}]}`, "Changed the block at 7, -59, 7")
			check(`setblock 6 -59 7 minecraft:chest{Items:[{Slot:0b,id:"minecraft:stick",count:5}]}`, "Changed the block at 6, -59, 7")
			check("setblock 7 -59 8 minecraft:stone", "Changed the block at 7, -59, 8")

			const positioned = "execute positioned 6.75 -59 7.75 run "
			const relative = "block ~.5 ~ ~.1"
			const modified = "Modified block data of 7, -59, 7"
			check(positioned+"data get "+relative+" Items[0].count", "7, -59, 7 has the following block data: 2")
			check("execute positioned 7.75 -58.25 7.25 run data get block ~-.5 ~-.5 ~.25 Items[0].count", "7, -59, 7 has the following block data: 2")
			check(positioned+"data modify storage parity:data sample set from "+relative+" Items[0].count", "Modified storage parity:data")
			check("data get storage parity:data sample", "Storage parity:data has the following contents: 2")
			check(positioned+"data modify "+relative+" Items[0].count set value 4", modified)
			check("data get block 7 -59 7 Items[0].count", "7, -59, 7 has the following block data: 4")
			check("data get block 6 -59 7 Items[0].count", "6, -59, 7 has the following block data: 5")
			check(positioned+"data merge "+relative+` {CustomName:"measured"}`, modified)
			check(positioned+"data remove "+relative+" CustomName", modified)

			const outOfWorld = "That position is out of this world!"
			const unloaded = "That position is not loaded"
			const invalidSource = "Invalid integer '7.1'...rom block 7.1 -59 7 Items<--[HERE]"
			for _, tc := range []struct{ command, want string }{
				{"data get block 7 -59 8", "The target block is not a block entity"},
				{"data get block 8 330 8", outOfWorld},
				{"data get block 8000 -59 8000", unloaded},
				{"data get block 30000000 -59 8", unloaded},
				{"data get block 7.1 -59 7", "Invalid integer '7.1'...get block 7.1 -59 7<--[HERE]"},
				{"data get block ~ ^ ~", "Cannot mix world & local coordinates (everything must either use ^ or not)...t block ~ ^ ~<--[HERE]"},
				{"data get block 7 -59", "Incomplete (expected 3 coordinates)...get block 7 -59<--[HERE]"},
				{"data modify storage parity:data sample set from block 8 330 8 Items", outOfWorld},
				{"data modify storage parity:data sample set from block 8000 -59 8000 Items", unloaded},
				{"data modify storage parity:data sample set from block 7.1 -59 7 Items", invalidSource},
				{"data modify storage parity:data sample insert 0 from block 7.1 -59 7 Items", invalidSource},
				{"data modify block 7 -59 7 Items insert 0 from block 7.1 -59 7 Items", invalidSource},
			} {
				check(tc.command, tc.want)
			}
			stop()
		})
	}
}
