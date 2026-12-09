//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedDataWildcardSetParity(t *testing.T) {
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
			const modify = "data modify storage parity:wildcard "
			const get = "data get storage parity:wildcard "
			const contents = "Storage parity:wildcard has the following contents: "
			const modified = "Modified storage parity:wildcard"
			const unchanged = "Nothing changed. The specified properties already have these values"
			const store = "execute store result score witness fixture run "
			const score = "scoreboard players get witness fixture"
			check("data merge storage parity:wildcard {list:[1,2,1],A:[B;1b,2b,1b],B:[B;1b,2b,1b],C:[B;1b,1b],D:[B;],E:[I;1,2],F:[L;1L,2L],G:[L;],plain:8,parents:[{list:[1,2]},{list:[3,4]}],empty:[]}", modified)
			check("scoreboard objectives add fixture dummy", "Created new objective [fixture]")

			check(store+modify+"A[] set value 1b", modified)
			check(score, "witness has 1 [fixture]")
			check(get+"A", contents+"[B; 1b, 1b, 1b]")
			check(store+modify+"A[] set value 1b", unchanged)
			check(score, "witness has 0 [fixture]")
			check(store+modify+"B[] set value 1", modified)
			check(score, "witness has 3 [fixture]")
			check(get+"B", contents+"[B; 1b, 1b, 1b]")
			check(store+modify+`C[] set value "bad"`, unchanged)
			check(score, "witness has 0 [fixture]")
			check(get+"C", contents+"[B;]")
			check(store+modify+`D[] set value "bad"`, modified)
			check(score, "witness has 1 [fixture]")
			check(get+"D", contents+"[B;]")

			check(modify+"E[] set value 2.5d", modified)
			check(get+"E", contents+"[I; 2, 2]")
			check(modify+"F[] set value -1.5d", modified)
			check(get+"F", contents+"[L; -2L, -2L]")
			check(modify+"G[] set value -2.5d", modified)
			check(get+"G", contents+"[L; -3L]")

			check(modify+`list[] set value "hello"`, modified)
			check(get+"list", contents+`["hello", "hello", "hello"]`)
			check(modify+"plain[] set value 4", unchanged)
			check(modify+"empty[] set value {a:1}", modified)
			check(get+"empty", contents+"[{a: 1}]")
			check(modify+"missing[] set value {a:2}", modified)
			check(get+"missing", contents+"[{a: 2}]")
			check(modify+"missingParent[8][] set value 4", "Found no elements matching missingParent[8]")
			check(get+"missingParent", contents+"[]")
			check(modify+"parents[-1].list[] set value 9", modified)
			check(get+"parents", contents+"[{list: [1, 2]}, {list: [9, 9]}]")
			check("execute store result storage parity:wildcard list[] int 1 run scoreboard players set witness fixture 9", "Set [fixture] for witness to 9")
			check(get+"list", contents+"[9, 9, 9]")
			stop()
		})
	}
}
