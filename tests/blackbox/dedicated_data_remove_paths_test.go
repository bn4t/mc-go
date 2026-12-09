//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
	"time"
)

func TestDedicatedDataRemovePathsParity(t *testing.T) {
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
			check("scoreboard objectives add fixture dummy", "Created new objective [fixture]")
			check(`data merge storage parity:remove {rows:[{kind:"a",n:1},{kind:"b",n:2},{kind:"a",n:3}],list:[1,2,3],typed:[I;5,6,7],bytes:[B;1b,2b,3b],longs:[L;1L,2L,3L],nested:{flag:1,v:2},"dotted.key":3}`, "Modified storage parity:remove")
			const storage = "data remove storage parity:remove "
			const get = "data get storage parity:remove "
			const contents = "Storage parity:remove has the following contents: "
			const modified = "Modified storage parity:remove"
			const unchanged = "Nothing changed. The specified properties already have these values"
			const result = "execute store result score witness fixture run "
			checkRemove := func(cmd, want string, count int) {
				t.Helper()
				check(result+cmd, want)
				check("scoreboard players get witness fixture", fmt.Sprintf("witness has %d [fixture]", count))
			}
			checkRemove(storage+"rows[].n", modified, 3)
			check(get+"rows", contents+`[{kind: "a"}, {kind: "b"}, {kind: "a"}]`)
			checkRemove(storage+`rows[{kind:"a"}]`, modified, 2)
			check(get+"rows", contents+`[{kind: "b"}]`)
			checkRemove(storage+"list[-2]", modified, 1)
			check(get+"list", contents+"[1, 3]")
			checkRemove(storage+"list[]", modified, 2)
			check(get+"list", contents+"[]")
			checkRemove(storage+"typed[-1]", modified, 1)
			check(get+"typed", contents+"[I; 5, 6]")
			checkRemove(storage+"typed[]", modified, 2)
			check(get+"typed", contents+"[I;]")
			checkRemove(storage+"bytes[]", modified, 3)
			check(get+"bytes", contents+"[B;]")
			checkRemove(storage+"longs[-1]", modified, 1)
			check(get+"longs", contents+"[L; 1L, 2L]")

			checkRemove(storage+"nested{flag:2}", unchanged, 0)
			check(get+"nested", contents+"{flag: 1, v: 2}")
			checkRemove(storage+"nested{flag:1}", modified, 1)
			check(get+"nested", "Found no elements matching nested")
			checkRemove(storage+"'dotted.key'", modified, 1)
			check(get+"'dotted.key'", "Found no elements matching 'dotted.key'")
			checkRemove(storage+`rows[{kind:"c"}]`, unchanged, 0)
			checkRemove(storage+`{rows:[{kind:"b"}]}`, unchanged, 0)
			checkRemove(storage+`{rows:[{kind:"b"}]}.rows`, modified, 1)
			check(get+"rows", "Found no elements matching rows")

			check("forceload add 0 0", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
			waitForcedTerrainReply(t, control, 170, "execute if loaded 8 -59 8", "Test passed")
			check("tick freeze", "The game is frozen")
			check(`setblock 7 -59 7 minecraft:chest{Items:[{Slot:0b,id:"minecraft:stick",count:3}]}`, "Changed the block at 7, -59, 7")
			checkRemove(`data remove block 7 -59 7 Items[{id:"minecraft:stick"}]`, "Modified block data of 7, -59, 7", 1)
			check("data get block 7 -59 7 Items", "7, -59, 7 has the following block data: []")
			check(`summon minecraft:armor_stand 5 -59 5 {Tags:["one","two"]}`, "Summoned new Armor Stand")
			const stand = "@e[type=armor_stand,limit=1]"
			checkRemove("data remove entity "+stand+" Tags[]", "Modified entity data of Armor Stand", 2)
			check("data get entity "+stand+" Tags", "Found no elements matching Tags")
			stop()
		})
	}
}
