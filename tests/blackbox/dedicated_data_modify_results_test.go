//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedDataModifyResultsParity(t *testing.T) {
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
			check("summon minecraft:armor_stand 5 -59 5 {Health:5.75f}", "Summoned new Armor Stand")
			check(`data merge storage parity:modify {i:3,compound:{x:1,y:2},list:[1,2],bytes:[B;127b,-1b],longs:[L;5000000000L,-1L],text:"plain",unicode:"A🌍BC"}`, "Modified storage parity:modify")
			check("scoreboard objectives add fixture dummy", "Created new objective [fixture]")

			const unchanged = "Nothing changed. The specified properties already have these values"
			const storage = "data modify storage parity:modify "
			const block = "data modify block 7 -59 7 "
			const entity = "data modify entity @e[type=armor_stand,limit=1] "
			const storeResult = "execute store result score witness fixture run "
			const getResult = "scoreboard players get witness fixture"
			for _, tc := range []struct{ command, want, result string }{
				{storage + "i set value 3", unchanged, "0"},
				{storage + "i set value 3b", "Modified storage parity:modify", "1"},
				{storage + "compound merge value {}", unchanged, "0"},
				{storage + "compound merge value {x:1}", unchanged, "0"},
				{storage + "compound merge value {x:5,y:6,z:7}", "Modified storage parity:modify", "1"},
				{storage + "list append value 4", "Modified storage parity:modify", "1"},
				{storage + "list prepend value 5", "Modified storage parity:modify", "1"},
				{storage + "list insert 1 value 9", "Modified storage parity:modify", "1"},
				{storage + "list merge value {v:1}", "Expected an object: got [5,9,1,2,4]", "0"},
				{storage + "bytes merge value {}", "Expected an object: got [B;127B,-1B]", "0"},
				{storage + "longs merge value {}", "Expected an object: got [L;5000000000L,-1L]", "0"},
				{storage + "compound merge from storage parity:modify text", `Expected an object: got "plain"`, "0"},
				{storage + "compound merge string storage parity:modify text 1 3", `Expected an object: got "la"`, "0"},
				{storage + "compound merge string storage parity:modify text -6", "Invalid substring indices: -1 to 5", "0"},
				{storage + "uncreated.leaf merge value 2b", "Expected an object: got 2b", "0"},
				{storage + "i.middle.leaf merge value {}", "Found no elements matching i.middle", "0"},
				{block + "Items[0].count set value 3", unchanged, "0"},
				{block + "Items[0].count set value 4", "Modified block data of 7, -59, 7", "1"},
				{block + "Items[0].count merge value {}", "Expected an object: got 4", "0"},
				{entity + "Health set value 5.75f", unchanged, "0"},
				{entity + "Health set value 5.5f", "Modified entity data of Armor Stand", "1"},
				{entity + "Health merge value {}", "Expected an object: got 5.5f", "0"},
			} {
				check("scoreboard players set witness fixture 9", "Set [fixture] for witness to 9")
				check(storeResult+tc.command, tc.want)
				check(getResult, "witness has "+tc.result+" [fixture]")
			}
			check("data get storage parity:modify compound", "Storage parity:modify has the following contents: {x: 5, y: 6, z: 7}")
			check("data get storage parity:modify list", "Storage parity:modify has the following contents: [5, 9, 1, 2, 4]")
			check("data get storage parity:modify i", "Storage parity:modify has the following contents: 3b")
			check("data get storage parity:modify uncreated", "Found no elements matching uncreated")
			const stringSource = "slice set string storage parity:modify "
			const sliceContents = "Storage parity:modify has the following contents: "
			check(storage+stringSource+"text -3 -1", "Modified storage parity:modify")
			check("data get storage parity:modify slice", sliceContents+`"ai"`)
			check(storage+stringSource+"text 5", "Modified storage parity:modify")
			check("data get storage parity:modify slice", sliceContents+`""`)
			check(storage+stringSource+"unicode 1 3", "Modified storage parity:modify")
			check("data get storage parity:modify slice", sliceContents+`"🌍"`)
			check(storage+stringSource+"unicode 2 3", "Modified storage parity:modify")
			check("data get storage parity:modify slice", sliceContents+`"?"`)
			check("data get block 7 -59 7 Items[0].count", "7, -59, 7 has the following block data: 4")
			check("data get entity @e[type=armor_stand,limit=1] Health", "Armor Stand has the following entity data: 5.5f")
			stop()
		})
	}
}
