//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
	"time"
)

// Include controls where a trailing period terminates a valid path.
// The last two open indices have different UTF-8 and UTF-16 lengths.
func queryPathCases() []string {
	return []string{
		"Items[", "Items[no", "Items[no]",
		"Items[+1]", "Items[12", "Items[.5]",
		"Items[1.2]", "Items[9223372036854775807]", "Items[-]",
		"Items[0]x", "Items[]tail", "Items[0]..id",
		"Items.", "Items..id", "Items.\".",
		"Items.'id", "Items[0].\"id\"tail", "$foo",
		"[0]", "{}", "..",
		"[", "[0", "[a]",
		"abc]", "\"foo\".", "foo}",
		"foo'", "foo\"", "foo.bar[",
		"foo[ 0]", "foo[]]", "\"é\"[",
		"\"😀\"[",
	}
}

func TestQueryPathErrorsParity(t *testing.T) {
	checkPlayerCommandRows(t, "", 237, "1fd9af20ce2fc6517cb8694fe488616176954212c6cbb3014028bc10d6e0052b", func(d *combatClock) []string {
		d.command("setblock 8 -59 8 chest{Items:[{Slot:0b,id:'minecraft:stone',count:2}]}", "commands.setblock.success")
		paths := append(queryPathCases(),
			"Items[1].", "Items[0].id.", "Items[0].id][",
			"Items[0][0]", "Items[+0]", "Items{foo",
			"Items{", "Items[{}]", "Items[{}x]",
			"Items[{]", "Items[{Slot:0b}]a", "Items[{Slot:0b}",
			"Items[{Slot:}]", "Items[{Slot:0b} ]", "Items[-0]",
			"Items.'\"invalid'", "\"x\\z\"", "'a\\n'",
			"\"foo\"bar", "\"a.b\"", "\"x\\",
			"Items[0]..", "Items[0].[1]", "Items.[0].id",
			"Items[0].{}", "Items[0]{}", "{foo",
			"{foo:1}.Items", "{}foo", "abc[ ]",
			"foo bar", "Items[ 12 ", "Items[ 0]",
			"Items[ ", "Items[.5 ", "\"abc\\\"d\"",
			"Items[0].id.x", "Items[0].id..x", "foo\\",
			"Missing.[0].bad", ":path", "[]",
			"{id:\"minecraft:chest\"}", "{id:\"minecraft:chest\"}[0]", "[0].",
		)
		var commands []string
		for _, prefix := range []string{"data get block 8 -59 8 ", "execute if data block 8 -59 8 ", "execute if items entity @s weapon.mainhand diamond run data get storage a:b "} {
			for _, path := range paths {
				commands = append(commands, prefix+path)
			}
		}
		return commands
	})
}

func TestDedicatedQueryPathErrorsParity(t *testing.T) {
	var official []string
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			c, stop := startDedicatedWorldRCON(t, jar, t.TempDir(), target, map[string]string{"pause-when-empty-seconds": "0"}, nil)
			defer c.Close()
			defer stop()
			n := int32(1001)
			check := func(s, want string) { t.Helper(); n++; checkRCONIPv4ReplyWithin(t, c, n, s, want, 40*time.Second) }
			check("forceload add 0 0", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
			waitForcedTerrainReply(t, c, 170, "execute if loaded 8 -59 8", "Test passed")
			check("tick freeze", "The game is frozen")
			check(`setblock 7 -59 7 minecraft:chest{Items:[{Slot:0b,id:"minecraft:diamond",count:2},{Slot:1b,id:"minecraft:diamond",count:4},{Slot:6b,id:"minecraft:apple",count:8,components:{"minecraft:custom_data":{key:"a|b",k:5}}},{Slot:7b,id:"minecraft:oak_planks",count:5},{Slot:8b,id:"minecraft:iron_pickaxe",count:1}]}`, "Changed the block at 7, -59, 7")

			age := dedicatedPauseGameTime(t, c)
			before := age()
			var rows []string
			for _, prefix := range []string{"data get block 7 -59 7 ", "execute if data block 7 -59 7 ", "execute if items block 7 -59 7 container.2 * run data get storage a:b "} {
				for _, path := range queryPathCases() {
					n++
					cmd := prefix + path
					row := fmt.Sprintf("%q => %q", cmd, forcedTerrainRCON(t, c, n, cmd))
					if i := len(rows); official != nil && row != official[i] {
						t.Errorf("row %d got %s want %s", i, row, official[i])
					}
					rows = append(rows, row)
				}
			}
			if got := age(); got != before {
				t.Fatalf("query paths moved world age from %d to %d", before, got)
			}
			if len(rows) != 102 {
				t.Fatalf("got %d commands", len(rows))
			}
			checkHiveRows(t, "Query paths", rows, "41334ac9e3b0bdbc2b6cd52691cd83025960b8e84d2e03be570f8af900a114d7")
			official = rows
		})
	}
}
