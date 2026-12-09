//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedDataCompoundTargetsParity(t *testing.T) {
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
			const modify = "data modify storage parity:filter "
			const get = "data get storage parity:filter "
			const contents = "Storage parity:filter has the following contents: "
			const changed = "Modified storage parity:filter"
			const unchanged = "Nothing changed. The specified properties already have these values"
			const store = "execute store result score witness fixture run "
			const score = "scoreboard players get witness fixture"

			check(`data merge storage parity:filter {kind:"root",obj:{kind:"a",v:1},scalar:7,n:{existing:{flag:2}},rows:[{flag:1}]}`, changed)
			check("scoreboard objectives add fixture dummy", "Created new objective [fixture]")
			check(store+modify+`{kind:"root"}.obj{kind:"a"}.v set value 4`, changed)
			check(score, "witness has 1 [fixture]")
			check(get+"obj", contents+`{kind: "a", v: 4}`)
			check(store+modify+`{kind:"other"}.obj.v set value 3`, `Found no elements matching {kind:"other"}`)
			check(score, "witness has 0 [fixture]")
			check(modify+`obj{kind:"other"}.v set value 3`, `Found no elements matching obj{kind:"other"}`)
			check(modify+`obj{kind:"other"} set value 3`, unchanged)
			check(modify+`obj{kind:"a"} set value {kind:"z",v:5}`, changed)
			check(get+"obj", contents+`{kind: "z", v: 5}`)

			check(modify+`absent{kind:"created"} set value 9`, unchanged)
			check(get+"absent", "Found no elements matching absent")
			check(modify+"n.new{flag:1}.v set value 8", changed)
			check(get+"n", contents+"{existing: {flag: 2}, new: {flag: 1, v: 8}}")
			check(modify+"scalar{flag:1}.v set value 8", "Found no elements matching scalar{flag:1}")

			check(modify+`{kind:"root"} set value {replaced:1}`, unchanged)
			check(modify+`{kind:"root"} merge value {added:1}`, changed)
			check(modify+`{kind:"other"} merge value {added:2}`, unchanged)
			check(get+"added", contents+"1")
			check(modify+`{kind:"other"} append value 1`, unchanged)
			check(modify+`absent{kind:"created"} merge value {v:8}`, changed)
			check(modify+`absent{kind:"other"} merge value {v:9}`, unchanged)
			check(get+"absent", contents+`{kind: "created", v: 8}`)
			check(modify+`absent{kind:"created"} prepend value 8`, `Expected a list: got {kind:"created",v:8}`)
			check(modify+`absentTwo{kind:"seeded"} append value 8`, `Expected a list: got {kind:"seeded"}`)
			check(get+"absentTwo", contents+`{kind: "seeded"}`)
			check(modify+`{kind:"root"}.absent{kind:"created"}.fresh append value 9`, changed)
			check(get+"absent", contents+`{kind: "created", v: 8, fresh: [9]}`)
			check(modify+`rows[-1].child{tag:"new"}.a set value 1`, changed)
			check(get+"rows", contents+`[{flag: 1, child: {a: 1, tag: "new"}}]`)
			check(`execute store result storage parity:filter obj{kind:"z"}.v int 1 run scoreboard players set witness fixture 8`, "Set [fixture] for witness to 8")
			check(get+"obj", contents+`{kind: "z", v: 8}`)
			check("execute store result storage parity:filter execNew{flag:3}.v int 1 run scoreboard players set witness fixture 9", "Set [fixture] for witness to 9")
			check(get+"execNew", contents+"{flag: 3, v: 9}")
			stop()
		})
	}
}
