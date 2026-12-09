//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedDataMergeParity(t *testing.T) {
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
			check(`setblock 7 -59 7 minecraft:chest{Items:[{Slot:0b,id:"minecraft:stick",count:3}]}`, "Changed the block at 7, -59, 7")
			check("setblock 9 -59 7 minecraft:chest", "Changed the block at 9, -59, 7")
			check("summon minecraft:armor_stand 5 -59 5 {Health:5.75f}", "Summoned new Armor Stand")
			check("scoreboard objectives add fixture dummy", "Created new objective [fixture]")

			const unchanged = "Nothing changed. The specified properties already have these values"
			const mergeStorage = "data merge storage parity:merge "
			const modifiedStorage = "Modified storage parity:merge"
			check("data merge storage parity:missing {}", unchanged)
			check("data get storage parity:missing", "Storage parity:missing has the following contents: {}")
			check(mergeStorage+"{nested:{a:1,b:2},arr:[I;1,2],i:3}", modifiedStorage)
			check(mergeStorage+"{nested:{a:1},arr:[I;1,2]}", unchanged)
			check(mergeStorage+"{nested:{a:2}}", modifiedStorage)
			check("data get storage parity:merge nested", "Storage parity:merge has the following contents: {a: 2, b: 2}")
			check(mergeStorage+"{i:3b}", modifiedStorage)
			check("data get storage parity:merge i", "Storage parity:merge has the following contents: 3b")
			check(mergeStorage+"{f:0f,d:0d}", modifiedStorage)
			check(mergeStorage+"{f:-0f,d:-0d}", unchanged)

			const mergeBlock = "data merge block 7 -59 7 "
			const modifiedBlock = "Modified block data of 7, -59, 7"
			check(mergeBlock+"{}", unchanged)
			check(mergeBlock+`{Items:[{Slot:0b,id:"minecraft:stick",count:3}]}`, unchanged)
			check(mergeBlock+`{Items:[{Slot:0b,id:"minecraft:stick",count:4}]}`, modifiedBlock)
			check(mergeBlock+"{x:8}", modifiedBlock)
			check("data get block 7 -59 7 x", "7, -59, 7 has the following block data: 7")
			check("data get block 9 -59 7 Items", "9, -59, 7 has the following block data: []")
			check("data merge block 9 -59 7 {Items:[]}", unchanged)

			const stand = "@e[type=armor_stand,limit=1]"
			const mergeEntity = "data merge entity " + stand + " "
			check(mergeEntity+"{}", unchanged)
			check(mergeEntity+"{Health:5.75f}", unchanged)
			check(mergeEntity+"{Health:5.5f}", "Modified entity data of Armor Stand")
			check("data get entity "+stand+" Health", "Armor Stand has the following entity data: 5.5f")

			const setWitness = "scoreboard players set witness fixture 9"
			const getWitness = "scoreboard players get witness fixture"
			const storeResult = "execute store result score witness fixture run "
			check(setWitness, "Set [fixture] for witness to 9")
			check(storeResult+mergeStorage+"{}", unchanged)
			check(getWitness, "witness has 0 [fixture]")
			check(setWitness, "Set [fixture] for witness to 9")
			check("execute store success score witness fixture run "+mergeStorage+"{}", unchanged)
			check(getWitness, "witness has 0 [fixture]")
			check(storeResult+mergeStorage+"{i:7}", modifiedStorage)
			check(getWitness, "witness has 1 [fixture]")
			stop()
		})
	}
}
