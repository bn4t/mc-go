//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedDataModifyPathCreationParity(t *testing.T) {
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
			const merge = "data merge storage parity:paths "
			const modify = "data modify storage parity:paths "
			const get = "data get storage parity:paths "
			const contents = "Storage parity:paths has the following contents: "
			const modified = "Modified storage parity:paths"
			const unchanged = "Nothing changed. The specified properties already have these values"
			const store = "execute store result score witness fixture run "
			const score = "scoreboard players get witness fixture"
			check(merge+"{blocked:1,rows:[{sentinel:2}]}", modified)
			check("scoreboard objectives add fixture dummy", "Created new objective [fixture]")

			check(store+modify+"absent.sub.field set value 1", modified)
			check(score, "witness has 1 [fixture]")
			check(get+"absent", contents+"{sub: {field: 1}}")
			check(store+modify+"absent.sub.extra merge value {foo:2}", modified)
			check(score, "witness has 1 [fixture]")
			check(get+"absent", contents+"{sub: {field: 1, extra: {foo: 2}}}")
			check(modify+"rows[0].missing.field set value 2", modified)
			check(get+"rows", contents+"[{sentinel: 2, missing: {field: 2}}]")

			check(modify+"empty.sub.leaf merge value {}", unchanged)
			check(get+"empty", contents+"{sub: {leaf: {}}}")
			check(modify+"blocked.child set value 1", unchanged)
			check(get+"blocked", contents+"1")
			check(modify+"bad.missing[0].x set value 3", "Found no elements matching bad.missing[0]")
			check(get+"bad", contents+"{missing: []}")
			check(modify+"bad.missing append value 5", modified)
			check(get+"bad", contents+"{missing: [5]}")

			check(modify+"built.list append value 1", modified)
			check(get+"built", contents+"{list: [1]}")
			check(modify+"built.other prepend value 2", modified)
			check(modify+"built.third insert 0 value 3", modified)
			check(get+"built", contents+"{other: [2], third: [3], list: [1]}")
			stop()
		})
	}
}
