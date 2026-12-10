//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedDataManyTargetsParity(t *testing.T) {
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
			const modify = "data modify storage parity:targets "
			const get = "data get storage parity:targets "
			const contents = "Storage parity:targets has the following contents: "
			const changed = "Modified storage parity:targets"
			const unchanged = "Nothing changed. The specified properties already have these values"
			const store = "execute store result score witness fixture run "
			const score = "scoreboard players get witness fixture"

			check(`data merge storage parity:targets {rows:[{kind:"a",score:1,list:[1]},{kind:"b",score:2,list:[2,3]},{kind:"a",score:1,list:[4]}],empty:[],bad:[{v:[1]},{v:3},{v:[3]}],objects:[{v:{}},{v:3},{v:{}}],vals:[{v:[1]},{v:[1,2,3]},{v:[4]}],typed:[I;],outer:[[1],[]],replace:[{x:1},{x:1}],nested:[[{x:2}],[],[7]],terminal:[]}`, changed)
			check("scoreboard objectives add fixture dummy", "Created new objective [fixture]")
			check(store+modify+`rows[{kind:"a"}].score set value 5`, changed)
			check(score, "witness has 2 [fixture]")
			check(store+modify+"rows[].score set value 5", changed)
			check(score, "witness has 1 [fixture]")
			check(store+modify+"rows[].score set value 5", unchanged)
			check(score, "witness has 0 [fixture]")
			check(store+modify+`rows[{kind:"a"}].list append value 9`, changed)
			check(score, "witness has 2 [fixture]")
			check(get+"rows", contents+`[{score: 5, kind: "a", list: [1, 9]}, {score: 5, kind: "b", list: [2, 3]}, {score: 5, kind: "a", list: [4, 9]}]`)

			check(modify+`rows[{kind:"new"}].score set value 7`, changed)
			check(get+"rows[-1]", contents+`{score: 7, kind: "new"}`)
			check(modify+`rows[{kind:"missing"}] set value {other:1}`, unchanged)
			check(modify+`rows[{kind:"missing"}] merge value {other:2}`, changed)
			check(get+"rows[-1]", contents+`{other: 2, kind: "missing"}`)
			check(modify+"empty[].v set value 8", changed)
			check(get+"empty", contents+"[{v: 8}]")
			check(modify+"typed[].v set value 7", "Found no elements matching typed[]")
			check(get+"typed", contents+"[I;]")
			check(modify+"terminal[] append value 2", changed)
			check(get+"terminal", contents+"[[2]]")

			check(store+modify+"bad[].v append value 8", "Expected a list: got 3")
			check(score, "witness has 0 [fixture]")
			check(get+"bad", contents+"[{v: [1, 8]}, {v: 3}, {v: [3]}]")
			check(store+modify+"objects[].v merge value {added:8}", "Expected an object: got 3")
			check(score, "witness has 0 [fixture]")
			check(get+"objects", contents+"[{v: {added: 8}}, {v: 3}, {v: {}}]")
			check(modify+"vals[].v insert -3 value 9", "Invalid list index: -1")
			check(modify+"vals[].v insert -2 value 9", changed)
			check(get+"vals", contents+"[{v: [9, 1]}, {v: [1, 2, 9, 3]}, {v: [9, 4]}]")

			check(store+modify+"outer[][] set value 4", changed)
			check(score, "witness has 2 [fixture]")
			check(get+"outer", contents+"[[4], [4]]")
			check(store+modify+"nested[][].x set value 4", changed)
			check(score, "witness has 2 [fixture]")
			check(get+"nested", contents+"[[{x: 4}], [{x: 4}], [7]]")
			check(modify+"replace[].x set value {n:1}", changed)
			check(modify+"replace[0].x.n set value 2", changed)
			check(get+"replace", contents+"[{x: {n: 2}}, {x: {n: 1}}]")
			check(`execute store result storage parity:targets rows[{kind:"a"}].score int 1 run scoreboard players set witness fixture 11`, "Set [fixture] for witness to 11")
			check(get+"rows[0].score", contents+"11")
			check(get+"rows[1].score", contents+"5")
			check(get+"rows[2].score", contents+"11")

			check("forceload add 0 0", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
			waitForcedTerrainReply(t, control, 170, "execute if loaded 8 -59 8", "Test passed")
			check("tick freeze", "The game is frozen")
			check(`setblock 7 -59 7 minecraft:chest{Items:[{Slot:0b,id:"minecraft:shulker_box",count:1,components:{"minecraft:container":[{slot:0,item:{id:"minecraft:stick"}}]}},{Slot:1b,id:"minecraft:shulker_box",count:1}]}`, "Changed the block at 7, -59, 7")
			const itemField = `Items[].components."minecraft:container"`
			const stone = ` value {slot:1,item:{id:"minecraft:stone"}}`
			check(`data get block 7 -59 7 Items[0].components."minecraft:container"[0].item.id`, `7, -59, 7 has the following block data: "minecraft:stick"`)
			check(store+"data modify block 7 -59 7 "+itemField+" insert 1"+stone, "Invalid list index: 1")
			check(score, "witness has 0 [fixture]")
			check(`data get block 7 -59 7 Items[0].components."minecraft:container"[1]`, `Found no elements matching Items[0].components."minecraft:container"[1]`)
			check(store+"data modify block 7 -59 7 "+itemField+" append"+stone, "Modified block data of 7, -59, 7")
			check(score, "witness has 2 [fixture]")
			check(`data get block 7 -59 7 Items[0].components."minecraft:container"[1].item.id`, `7, -59, 7 has the following block data: "minecraft:stone"`)
			check(`data get block 7 -59 7 Items[1].components."minecraft:container"[0].item.id`, `7, -59, 7 has the following block data: "minecraft:stone"`)
			stop()
		})
	}
}
