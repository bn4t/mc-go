//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
	"time"
)

// Keep the submitted bytes and the entire UTF-8 reply, including
// trailing spaces, control characters and commands with no feedback.
func TestDedicatedCommandEndParity(t *testing.T) {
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
			run := func(commands []string, prefix string, tails ...string) {
				t.Helper()
				for _, verb := range commands {
					for _, trailing := range tails {
						cmd := prefix + verb + trailing
						// Successful clock queries vary at startup. Only malformed
						// step requests belong in the frozen interval.
						switch cmd {
						case "time query day", "time query gametime", "execute run time query day", "time query time", "tick step", "tick query":
							continue
						}
						n++
						reply := forcedTerrainRCON(t, c, n, cmd)
						row := fmt.Sprintf("%q => %q", cmd, reply)
						if official != nil && len(rows) < len(official) && row != official[len(rows)] {
							t.Errorf("row %d got %s, want %s", len(rows), row, official[len(rows)])
						}
						rows = append(rows, row)
					}
				}
			}
			queries := []string{
				"time query day",
				"time query gametime",
				"time query daytime",
				"time query unknown",
				"time query",
				"time query day nope",
				"data get block 7 -59 7",
				"data get block 7 -59 7 Items[0].id",
				"data get block 7 -59 7 Items[0].count",
				"data get block 7 -59 7 Items[0].count 2",
				"data get block 7 -59 7 Items[0].count b",
				"data get storage foo:z nowhere",
				"data get entity @s SelectedItemSlot",
				"execute if loaded 7 -59 7",
				"execute if items block 7 -59 7 container.0 *",
				"execute if block 7 -59 7 chest",
				"execute if data block 7 -59 7 Items",
				"execute if entity @e[tag=nowhere]",
				"execute run time query day",
				"execute run",
				"execute",
				"setblock 5 280 8 stone",
				"setblock 5 280 8 stone replace",
				"scoreboard objectives list",
				"scoreboard players list",
				"list",
				"seed",
				"difficulty",
				"gamerule minecraft:keep_inventory",
				"weather clear",
				"tick query",
				"say hello",
			}
			run(queries, "", "", " ", "  ", "   ", "\t", " \t", "\t ")
			run(queries, "execute if items block 7 -59 7 container.2 apple run ", " ", "  ", "\t")
			controls := []string{
				"time query time",
				"time query day repetition",
				"time query moon_phase",
				"time query day x",
				"time query nope:noop",
				"time query day repetition extra",
				"data get block 7 -59 7 Items[0]",
				"data get block 7 -59 7 Items[0].\"count\"",
				"data get block 7 -59 7 Items[]",
				"data get block 7 -59 7 Items[{Slot:0b}]",
				"data get block 7 -59 7 Items[",
				"data get block 7 -59 7 Items[0].count 1b",
				"data get block 7 -59 7 Items[0].count 4 extra",
				"data get entity @s",
				"data get storage a:a",
				"execute if data block 7 -59 7 Items[0]",
				"execute if data block 7 -59 7 Items[0].id",
				"execute if score fake bad matches 1",
				"execute if entity @s",
				"execute if block 7 -59 7 not_a_block",
				"execute run execute",
				"setblock 6 279 7 minecraft:qqq",
				"setblock 6 279 7 stone bad",
				"setblock 6 279 7 stone keep",
				"scoreboard players list foo",
				"scoreboard players list @s",
				"list uuids",
				"difficulty easy",
				"gamerule random_tick_speed",
				"gamerule keep_inventory false",
				"gamerule random_tick_speed 3",
				"tick freeze",
				"tick step",
				"weather rain 3t",
				"execute run list",
			}
			run(controls, "", "", " ", "  ", "\t", " \t", "\t ")
			run(controls, "execute if items block 7 -59 7 container.2 * run ", "", " ", "  ", "\t")
			if got := age(); got != before {
				t.Fatalf("commands moved frozen world age from %d to %d", before, got)
			}
			if len(rows) != 664 {
				t.Fatalf("expected 664 replies, got %d", len(rows))
			}
			checkHiveRows(t, "Command endings", rows, "47c0f5501e5704aa181c50f50545ba6e5405de829d7e9a8e0acea6d28d5405ad")
			official = rows
		})
	}
}
