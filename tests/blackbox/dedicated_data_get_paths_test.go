//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedDataGetPathsParity(t *testing.T) {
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
			check(`data merge storage parity:selectors {rows:[{kind:"a",n:4},{kind:"b",n:7}],nested:{marker:1,v:5},scalar:1,arr:[I;2,9],"dotted.name":"value"}`, "Modified storage parity:selectors")
			check(`setblock 7 -59 7 minecraft:chest{Items:[{Slot:0b,id:"minecraft:stick",count:3}]}`, "Changed the block at 7, -59, 7")
			check("summon minecraft:armor_stand 5 -59 5", "Summoned new Armor Stand")
			check("scoreboard objectives add fixture dummy", "Created new objective [fixture]")

			const queryStorage = "data get storage parity:selectors "
			const contents = "Storage parity:selectors has the following contents: "
			const empty = "Found no elements matching "
			const multiple = "This argument accepts a single NBT value"
			for _, tc := range []struct{ path, want string }{
				{"rows[-1].n", contents + "7"},
				{"rows[-2].n 2", "rows[-2].n in storage parity:selectors after scale factor of 2.00 is 8"},
				{`rows[{kind:"b"}].n`, contents + "7"},
				{`rows[{kind: "b"}].n 2`, `rows[{kind: "b"}].n in storage parity:selectors after scale factor of 2.00 is 14`},
				{"rows[].n", multiple},
				{"rows[].n 2", multiple},
				{`rows[{kind:"c"}].n`, empty + `rows[{kind:"c"}]`},
				{"rows[-3].n", empty + "rows[-3]"},
				{"nested{marker:1}.v", contents + "5"},
				{"nested{marker:2}.v", empty + "nested{marker:2}"},
				{"{scalar:1}.nested.v", contents + "5"},
				{"{scalar:2}.nested.v", empty + "{scalar:2}"},
				{"arr[-1]", contents + "9"},
				{"arr[]", multiple},
				{"'dotted.name'", contents + `"value"`},
				{"missing.leaf", empty + "missing"},
				{"rows[].missing", empty + "rows[].missing"},
			} {
				check(queryStorage+tc.path, tc.want)
			}
			check("data get block 7 -59 7 Items[].count", "7, -59, 7 has the following block data: 3")
			check(`data get block 7 -59 7 Items[{id:"minecraft:stick"}].count 2`, `Items[{id:"minecraft:stick"}].count on block 7, -59, 7 after scale factor of 2.00 is 6`)
			const queryEntity = "data get entity @e[type=armor_stand,limit=1] "
			check(queryEntity+"Pos[-1]", "Armor Stand has the following entity data: 5.5d")
			check(queryEntity+"Pos[]", multiple)

			check("scoreboard players set witness fixture 9", "Set [fixture] for witness to 9")
			const storeResult = "execute store result score witness fixture run "
			check(storeResult+queryStorage+"rows[].n", multiple)
			check("scoreboard players get witness fixture", "witness has 0 [fixture]")
			check(storeResult+queryStorage+"rows[-1].n 2", "rows[-1].n in storage parity:selectors after scale factor of 2.00 is 14")
			check("scoreboard players get witness fixture", "witness has 14 [fixture]")
			stop()
		})
	}
}
