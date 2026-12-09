//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedExecuteDataCountsParity(t *testing.T) {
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
			check(`setblock 7 -59 7 minecraft:chest{Items:[{Slot:0b,id:"minecraft:diamond",count:2},{Slot:1b,id:"minecraft:diamond",count:4}]}`, "Changed the block at 7, -59, 7")

			check("execute if data block 7 -59 7 Items[]", "Test passed. Count: 2")
			check("execute if data block 7 -59 7 Items[].count", "Test passed. Count: 2")
			check("execute if data block 7 -59 7 Items[-1].count", "Test passed. Count: 1")
			check("execute unless data block 7 -59 7 Items[].count", "Test failed. Count: 2")
			check("execute if data block 7 -59 7 Items[].unused", "Test failed")
			check("execute unless data block 7 -59 7 Items[].unused", "Test passed")

			check("data modify storage parity:counts payload set value {outer:[{list:[1,2]},{list:[3]}],bytes:[B;1b,2b],ints:[I;1,2,3],longs:[L;1L,2L,3L,4L]}", "Modified storage parity:counts")
			const data = "data storage parity:counts payload."
			for _, tc := range []struct{ path, want string }{
				{"outer[].list[]", "Test passed. Count: 3"},
				{"outer[-1].list[]", "Test passed. Count: 1"},
				{"bytes[]", "Test passed. Count: 2"},
				{"ints[]", "Test passed. Count: 3"},
				{"longs[]", "Test passed. Count: 4"},
			} {
				check("execute if "+data+tc.path, tc.want)
			}
			check("scoreboard objectives add counts dummy", "Created new objective [counts]")
			const store = "execute store result score result counts "
			const get = "scoreboard players get result counts"
			check(store+"if "+data+"outer[].list[]", "Test passed. Count: 3")
			check(get, "result has 3 [counts]")
			check(store+"unless "+data+"outer[].list[]", "Test failed. Count: 3")
			check(get, "result has 0 [counts]")
			stop()
		})
	}
}
