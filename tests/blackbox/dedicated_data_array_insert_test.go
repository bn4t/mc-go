//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedDataArrayInsertionParity(t *testing.T) {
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
			const modify = "data modify storage parity:array "
			const get = "data get storage parity:array "
			const contents = "Storage parity:array has the following contents: "
			const modified = "Modified storage parity:array"
			const unchanged = "Nothing changed. The specified properties already have these values"
			const store = "execute store result score witness fixture run "
			const score = "scoreboard players get witness fixture"
			check("data merge storage parity:array {B:[B;1b,2b],I:[I;1,2],L:[L;1L,2L],notArray:4}", modified)
			check("scoreboard objectives add fixture dummy", "Created new objective [fixture]")
			check(store+modify+"B append value 200", modified)
			check(score, "witness has 1 [fixture]")
			check(get+"B", contents+"[B; 1b, 2b, -56b]")
			check(modify+"B prepend value -1", modified)
			check(modify+"B insert -2 value 3L", modified)
			check(get+"B", contents+"[B; -1b, 1b, 2b, 3b, -56b]")

			check(modify+"I append value 3b", modified)
			check(modify+"I prepend value -3.5d", modified)
			check(modify+"I insert -1 value 5000000000L", modified)
			const integers = "[I; -4, 1, 2, 3, 705032704]"
			check(get+"I", contents+integers)
			check(modify+"L append value -3.5d", modified)
			check(modify+"L insert 1 value 4", modified)
			check(get+"L", contents+"[L; 1L, 4L, 2L, -4L]")

			check(store+modify+`I append value "ignored"`, unchanged)
			check(score, "witness has 0 [fixture]")
			check(modify+"I insert 99 value 7", "Invalid list index: 99")
			check(modify+"I insert -99 value 7", "Invalid list index: -93")
			check(modify+"notArray append value 7", "Expected a list: got 4")
			check(get+"I", contents+integers)
			stop()
		})
	}
}
