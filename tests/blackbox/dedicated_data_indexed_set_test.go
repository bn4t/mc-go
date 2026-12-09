//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedDataIndexedSetParity(t *testing.T) {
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
			const modify = "data modify storage parity:set "
			const get = "data get storage parity:set "
			const contents = "Storage parity:set has the following contents: "
			const modified = "Modified storage parity:set"
			const unchanged = "Nothing changed. The specified properties already have these values"
			const store = "execute store result score witness fixture run "
			const score = "scoreboard players get witness fixture"
			check("data merge storage parity:set {B:[B;1b,2b],I:[I;1,2],L:[L;1L,2L],list:[7,8],rows:[{list:[1,2]},{list:[3,4]}]}", modified)
			check("scoreboard objectives add fixture dummy", "Created new objective [fixture]")

			check(store+modify+"I[0] set value 1b", modified)
			check(score, "witness has 1 [fixture]")
			check(store+modify+"I[0] set value 1", unchanged)
			check(score, "witness has 0 [fixture]")
			check(modify+"I[-1] set value -3.5d", modified)
			check(get+"I", contents+"[I; 1, -4]")
			check(modify+"I[99] set value 7", unchanged)
			check(modify+"I[-99] set value 7", unchanged)

			check(modify+"B[-1] set value 200", modified)
			check(modify+"B[-1] set value 200", modified)
			check(modify+`B[0] set value "bad"`, unchanged)
			check(get+"B", contents+"[B; 1b, -56b]")
			check(modify+"L[-2] set value 5000000000L", modified)
			check(modify+"L[1] set value -3.5d", modified)
			check(get+"L", contents+"[L; 5000000000L, -4L]")

			check(modify+"list[-2] set value 9", modified)
			check(get+"list", contents+"[9, 8]")
			check(modify+"rows[-1].list[-1] set value 10", modified)
			check(get+"rows", contents+"[{list: [1, 2]}, {list: [3, 10]}]")
			check("execute store result storage parity:set I[-1] int 1 run scoreboard players set witness fixture 6", "Set [fixture] for witness to 6")
			check(get+"I", contents+"[I; 1, 6]")
			stop()
		})
	}
}
