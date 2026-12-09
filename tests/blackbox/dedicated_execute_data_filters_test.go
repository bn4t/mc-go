//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedExecuteDataFiltersParity(t *testing.T) {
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
			check(`data modify storage parity:filters payload set value {outer:[{kind:"a",list:[1,2]},{kind:"b",list:[3]},{kind:"a",list:[4]}],"dotted.key":{kind:"quote",values:[1,2]},ints:[I;1,2,3]}`, "Modified storage parity:filters")
			const data = "data storage parity:filters "
			for _, tc := range []struct{ path, want string }{
				{`payload.outer[{kind:"a"}]`, "Test passed. Count: 2"},
				{`payload.outer[{kind: "a"}].list[]`, "Test passed. Count: 3"},
				{`payload.outer[{kind:"b",list:[3]}].list[]`, "Test passed. Count: 1"},
				{`payload.outer[{kind:"z"}]`, "Test failed"},
				{`payload.outer[].list{kind:"a"}`, "Test failed"},
				{`payload.ints[{}]`, "Test failed"},
				{`payload."dotted.key"{kind:"quote"}.values[]`, "Test passed. Count: 2"},
				{`payload.'dotted.key'{kind:"quote"}.values[]`, "Test passed. Count: 2"},
				{`{payload:{outer:[{kind:"a"}]}}.payload.outer[]`, "Test passed. Count: 3"},
				{`{payload:{outer:[{kind:"c"}]}}.payload.outer[]`, "Test failed"},
				{`{payload:{outer:[{kind:"a"}]}}`, "Test passed. Count: 1"},
				{`{}.payload.outer[]`, "Test passed. Count: 3"},
			} {
				check("execute if "+data+tc.path, tc.want)
			}
			check("scoreboard objectives add counts dummy", "Created new objective [counts]")
			const store = "execute store result score result counts "
			const path = `payload.outer[{kind:"a"}].list[]`
			check(store+"if "+data+path, "Test passed. Count: 3")
			check("scoreboard players get result counts", "result has 3 [counts]")
			check("execute unless "+data+path, "Test failed. Count: 3")
			stop()
		})
	}
}
