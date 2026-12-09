//go:build blackbox

package blackbox

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/nbt"
)

func TestDedicatedDataModifySourcesParity(t *testing.T) {
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "0"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, settings, nil)
			request := int32(81)
			check := func(command, want string) {
				t.Helper()
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 40*time.Second)
				request++
			}
			const modify = "data modify storage parity:dst "
			const get = "data get storage parity:dst "
			const contents = "Storage parity:dst has the following contents: "
			const from = " from storage parity:src "
			const sourceString = " string storage parity:src "
			const modified = "Modified storage parity:dst"
			const unchanged = "Nothing changed. The specified properties already have these values"
			const store = "execute store result score witness fixture run "
			const score = "scoreboard players get witness fixture"

			check(`data merge storage parity:src {nums:[1,2,3],overlay:[{x:4},{x:{new:2}}],restore:[{a:2},{a:1}],alias:[{nested:{a:1}},{nested:{b:2}}],mixed:[{bad:0},7,8],strings:["first","middle","last"],short:["hello","no"],empty:[]}`, "Modified storage parity:src")
			check("data merge storage parity:dst {array:[I;1],list:[8],overlay:{x:{keep:3}},restore:{a:1}}", modified)
			check("scoreboard objectives add fixture dummy", "Created new objective [fixture]")

			check(store+modify+"value set"+from+"nums[]", modified)
			check(score, "witness has 1 [fixture]")
			check(get+"value", contents+"3")
			check(store+modify+"value set"+from+"nums[]", unchanged)
			check(score, "witness has 0 [fixture]")
			check(modify+"value set"+from+"overlay[{x:4}].x", modified)
			check(get+"value", contents+"4")
			check(store+modify+"list append"+from+"nums[]", modified)
			check(score, "witness has 1 [fixture]")
			check(get+"list", contents+"[8, 1, 2, 3]")
			check(modify+"list prepend"+from+"nums[]", modified)
			check(get+"list", contents+"[1, 2, 3, 8, 1, 2, 3]")
			check(modify+"list insert -2"+from+"nums[]", modified)
			check(get+"list", contents+"[1, 2, 3, 8, 1, 2, 1, 2, 3, 3]")
			check(modify+"array insert 0"+from+"mixed[]", modified)
			check(get+"array", contents+"[I; 7, 8, 1]")
			check(modify+"array insert 99"+from+"alias[]", unchanged)
			check(modify+"mixed append"+from+"mixed[]", modified)
			check(get+"mixed", contents+"[{bad: 0}, 7, 8]")
			check(get+"mixed[1]", contents+"7")

			check(modify+"overlay merge"+from+"overlay[]", modified)
			check(get+"overlay", contents+"{x: {new: 2, keep: 3}}")
			check(modify+"restore merge"+from+"restore[]", unchanged)
			check(modify+"restore merge"+from+"mixed[]", "Expected an object: got 7")
			check(get+"restore", contents+"{a: 1}")
			check(modify+"alias merge"+from+"alias[]", modified)
			check("data get storage parity:src alias", "Storage parity:src has the following contents: [{nested: {a: 1}}, {nested: {b: 2}}]")
			check(store+modify+"new.path set"+from+"empty[]", "Found no elements matching empty[]")
			check(score, "witness has 0 [fixture]")
			check(get+"new", "Found no elements matching new")
			check(modify+"new.path set"+from+"alias[].missing.tail", "Found no elements matching alias[].missing")

			check(modify+"value set"+sourceString+"strings[] 1 3", modified)
			check(get+"value", contents+`"as"`)
			check(modify+"value set"+sourceString+"short[] 1 3", "Invalid substring indices: 1 to 3")
			check(get+"value", contents+`"as"`)

			check("forceload add 0 0", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
			waitForcedTerrainReply(t, control, 170, "execute if loaded 8 -59 8", "Test passed")
			check("tick freeze", "The game is frozen")
			check("setblock 7 -59 7 minecraft:oak_sign", "Changed the block at 7, -59, 7")
			check(`data modify block 7 -59 7 front_text.messages[] set value "hello"`, "Modified block data of 7, -59, 7")
			check(modify+"sign append string block 7 -59 7 front_text.messages[] 1 3", modified)
			check(get+"sign", contents+`["el", "el", "el", "el"]`)
			check("summon minecraft:armor_stand 5 -59 5 {Rotation:[10f,20f]}", "Summoned new Armor Stand")
			check(modify+"stand append from entity @e[type=armor_stand,limit=1] Rotation[]", modified)
			check(get+"stand", contents+"[10.0f, 20.0f]")
			check("data modify entity @e[type=armor_stand,limit=1] Rotation[] set from storage parity:dst array[]", "Modified entity data of Armor Stand")
			check("data get entity @e[type=armor_stand,limit=1] Rotation", "Armor Stand has the following entity data: [1.0f, 1.0f]")
			stop()

			file, err := os.Open(filepath.Join(dir, "world", "data", "parity", "command_storage.dat"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			raw, err := readGzipNBTBlackbox(file)
			if err != nil {
				t.Fatal(err)
			}
			root, _ := raw.(map[string]any)
			data, _ := root["data"].(map[string]any)
			storage, _ := data["contents"].(map[string]any)
			dst, _ := storage["dst"].(map[string]any)
			want := nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"bad": int32(0)},
				map[string]any{"": int32(7)},
				map[string]any{"": int32(8)},
			}}
			if got := dst["mixed"]; !reflect.DeepEqual(got, want) {
				t.Fatalf("saved mixed list = %#v, want %#v", got, want)
			}
		})
	}
}
