//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
	"time"
)

func TestDedicatedDataGetResultsParity(t *testing.T) {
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
			check(`data merge storage parity:scale {b:100b,i:3,n:-3,d:1.75d,big:9223372036854775807L,z:"stone"}`, "Modified storage parity:scale")
			check(`data merge storage parity:typed {n:-1.75d,z:"42",u:"é😃",L:[I;3,5],B:[B;1b,2b,3b],A:[L;1L,2L,3L,4L],S:[1,2,3],nested:{one:1,two:2}}`, "Modified storage parity:typed")
			check("scoreboard objectives add fixture dummy", "Created new objective [fixture]")

			const blockGet = "data get block 7 -59 7 "
			const entityGet = "data get entity @e[type=armor_stand,limit=1] "
			const storageGet = "data get storage parity:scale "
			const typedGet = "data get storage parity:typed "
			for _, tc := range []struct {
				command, want string
				result        int
			}{
				{blockGet + "Items[0].count -.5", "Items[0].count on block 7, -59, 7 after scale factor of -0.50 is -2", -2},
				{entityGet + "Health -.5", "Health on Armor Stand after scale factor of -0.50 is -3", -3},
				{storageGet + "n .5", "n in storage parity:scale after scale factor of 0.50 is -2", -2},
				{storageGet + "d 10", "d in storage parity:scale after scale factor of 10.00 is 17", 17},
				{storageGet + "b 10", "b in storage parity:scale after scale factor of 10.00 is 1000", 1000},
				{storageGet + "big 2", "big in storage parity:scale after scale factor of 2.00 is 2147483647", 2147483647},
				{storageGet + "big -2", "big in storage parity:scale after scale factor of -2.00 is -2147483648", -2147483648},
				{storageGet + "big", "Storage parity:scale has the following contents: 9223372036854775807L", 2147483647},
				{storageGet + "i 1.005", "i in storage parity:scale after scale factor of 1.01 is 3", 3},
				{storageGet + "i -.005", "i in storage parity:scale after scale factor of -0.01 is -1", -1},
				{storageGet + "i -0", "i in storage parity:scale after scale factor of -0.00 is 0", 0},
				{storageGet + "z .5", "Can't get z; only numeric tags are allowed", 0},
				{storageGet + "missing .5", "Found no elements matching missing", 0},
				{typedGet + "n", "Storage parity:typed has the following contents: -1.75d", -2},
				{typedGet + "z", `Storage parity:typed has the following contents: "42"`, 2},
				{typedGet + "u", `Storage parity:typed has the following contents: "é😃"`, 3},
				{typedGet + "L", "Storage parity:typed has the following contents: [I; 3, 5]", 2},
				{typedGet + "B", "Storage parity:typed has the following contents: [B; 1b, 2b, 3b]", 3},
				{typedGet + "A", "Storage parity:typed has the following contents: [L; 1L, 2L, 3L, 4L]", 4},
				{typedGet + "S", "Storage parity:typed has the following contents: [1, 2, 3]", 3},
				{typedGet + "nested", "Storage parity:typed has the following contents: {one: 1, two: 2}", 2},
				{"data get storage parity:typed", `Storage parity:typed has the following contents: {A: [L; 1L, 2L, 3L, 4L], B: [B; 1b, 2b, 3b], S: [1, 2, 3], u: "é😃", z: "42", L: [I; 3, 5], nested: {one: 1, two: 2}, n: -1.75d}`, 1},
			} {
				check("execute store result score witness fixture run "+tc.command, tc.want)
				check("scoreboard players get witness fixture", fmt.Sprintf("witness has %d [fixture]", tc.result))
			}
			const stringSource = " set string storage parity:typed u "
			check("data modify storage parity:typed high"+stringSource+"1 2", "Modified storage parity:typed")
			check("data modify storage parity:typed low"+stringSource+"2 3", "Modified storage parity:typed")
			check("data modify storage parity:typed pair"+stringSource+"1 3", "Modified storage parity:typed")
			for _, tc := range []struct {
				path, value string
				length      int
			}{
				{"high", `"?"`, 1},
				{"low", `"?"`, 1},
				{"pair", `"😃"`, 2},
			} {
				check("execute store result score witness fixture run "+typedGet+tc.path, "Storage parity:typed has the following contents: "+tc.value)
				check("scoreboard players get witness fixture", fmt.Sprintf("witness has %d [fixture]", tc.length))
			}
			for _, tc := range []struct{ command, want string }{
				{blockGet + "Items .5", "Can't get Items; only numeric tags are allowed"},
				{entityGet + "Pos .5", "Can't get Pos; only numeric tags are allowed"},
				{typedGet + "nested .5", "Can't get nested; only numeric tags are allowed"},
				{typedGet + "L .5", "Can't get L; only numeric tags are allowed"},
				{storageGet + "i +1", "Expected double...y:scale i +1<--[HERE]"},
				{storageGet + "i 1e2", "Expected whitespace to end one argument, but found trailing data...:scale i 1e2<--[HERE]"},
				{storageGet + "i NaN", "Expected double...y:scale i NaN<--[HERE]"},
				{storageGet + "i 2 garbage", "Incorrect argument for command...scale i 2 garbage<--[HERE]"},
				{storageGet + "i 1.2.3", "Invalid double '1.2.3'...y:scale i 1.2.3<--[HERE]"},
			} {
				check(tc.command, tc.want)
			}
			check("scoreboard players set witness fixture 9", "Set [fixture] for witness to 9")
			check("execute store success score witness fixture run "+storageGet+"missing +1", "Expected double...e missing +1<--[HERE]")
			check("scoreboard players get witness fixture", "witness has 9 [fixture]")
			check("execute store success score witness fixture run "+storageGet+"missing", "Found no elements matching missing")
			check("scoreboard players get witness fixture", "witness has 0 [fixture]")
			stop()
		})
	}
}
