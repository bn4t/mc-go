//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/internal/world"
)

// TestBucketInvalidFontCommandParity checks command errors and retained
// inventory, with controls for accepted font IDs and unrelated custom data.
func TestBucketInvalidFontCommandParity(t *testing.T) {
	badSpace := "Not a valid resource location: bad space Non [a-z0-9/._-] character in path of location: minecraft:bad space"
	cases := []struct{ input, message string }{
		{`{text:"Tide",font:"UPPER:bad"}`, "Not a valid resource location: UPPER:bad Non [a-z0-9_.-] character in namespace of identifier: UPPER:bad"},
		{`{text:"Tide",font:"minecraft:UPPER"}`, "Not a valid resource location: minecraft:UPPER Non [a-z0-9/._-] character in path of location: minecraft:UPPER"},
		{`{text:"Tide",font:"bad space"}`, badSpace},
		{`{text:"Tide",font:"a:b:c"}`, "Not a valid resource location: a:b:c Non [a-z0-9/._-] character in path of location: a:b:c"},
		{`{text:"Tide",font:"@bad"}`, "Not a valid resource location: @bad Non [a-z0-9/._-] character in path of location: minecraft:@bad"},
		{`{text:"Tide",font:5}`, "Not a string"},
		{`{text:"Tide",hover_event:{action:"show_text",value:{text:"Fin",font:"bad space"}}}`, badSpace},
		{`{translate:"example.missing",with:[{text:"Fin",font:"bad space"}]}`, `Failed to parse either. First: Failed to parse either. First: Not a string; Second: Not a list: {translate:"example.missing",with:[{font:"bad space",text:"Fin"}]}; Second: No matching codec found`},
		{`{selector:"@a",separator:{text:"Fin",font:"bad space"}}`, `Failed to parse either. First: Failed to parse either. First: Not a string; Second: Not a list: {selector:"@a",separator:{font:"bad space",text:"Fin"}}; Second: No matching codec found`},
		{`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_name:{text:"Fin",font:"bad space"}}}}`, badSpace + ` missed input: {custom_name:{font:"bad space",text:"Fin"}}`},
	}
	controls := []struct {
		input string
		want  any
	}{
		{`{text:"Tide",font:""}`, map[string]any{"text": "Tide", "font": "minecraft:"}},
		{`{text:"Tide",font:":"}`, map[string]any{"text": "Tide", "font": "minecraft:"}},
		{`{text:"Tide",font:"minecraft:"}`, map[string]any{"text": "Tide", "font": "minecraft:"}},
		{`{text:"Tide",font:"a-b.c_1:abc/def-1._"}`, map[string]any{"text": "Tide", "font": "a-b.c_1:abc/def-1._"}},
		{`{nbt:"Health",entity:"@s",separator:{text:"Fin",font:"bad space"}}`, map[string]any{"nbt": "Health", "entity": "@s"}},
		{`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_data:{font:"bad space"}}}}`, map[string]any{"text": "Tide", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{"minecraft:custom_data": map[string]any{"font": "bad space"}}}}},
	}
	checkBucketComponentCommandParity(t, "FontProbe", cases, controls)
}

// checkBucketComponentCommandParity exercises each failure against a seeded
// slot and each accepted component through its item-command slot receipt.
func checkBucketComponentCommandParity(t *testing.T, player string, cases []struct{ input, message string }, controls []struct {
	input string
	want  any
}) {
	t.Helper()
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(player)}, nil)
	defer tg.cleanup()
	for _, leg := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(leg.name, func(t *testing.T) {
			c, pr, pw := joinPlayBlackbox(t, leg.addr, player)
			defer c.Close()
			awaitPlayReadyBlackbox(t, leg.name, c, pr, pw)
			sink := newChatSinkTP(pr, pw)
			for i, tc := range cases {
				t.Run(fmt.Sprintf("case%d", i), func(t *testing.T) {
					sendCommand(t, pw, `item replace entity @s hotbar.0 with minecraft:stone 1`)
					sendCommand(t, pw, `execute if entity @s[nbt={SelectedItem:{id:"minecraft:stone",count:1}}] run say COMPONENT_SEEDED`)
					sendCommand(t, pw, "say COMPONENT_READY")
					if !structureSaidBB(waitForExactSayBB(t, sink, "COMPONENT_READY", 10*time.Second), "COMPONENT_SEEDED") {
						t.Fatal("stone sentinel was not installed")
					}
					command := fmt.Sprintf(`item replace entity @s hotbar.0 with minecraft:cod_bucket[custom_name=%s] 1`, tc.input)
					sendCommand(t, pw, command)
					sendCommand(t, pw, "say COMPONENT_END")
					lines := waitForExactSayBB(t, sink, "COMPONENT_END", 10*time.Second)
					errorSeen, contextSeen := false, false
					for _, line := range lines {
						if key, args, ok := componentArgs(line); ok && key == "arguments.item.component.malformed" && reflect.DeepEqual(args, []any{"minecraft:custom_name", tc.message}) {
							errorSeen = true
						}
						if tree, ok := componentTree(line, true); ok && !structureSaidBB([]string{line}, "COMPONENT_END") {
							contextSeen = contextSeen || tree == timeGrammarContextBB(command, strings.Index(command, tc.input))
						}
					}
					if !errorSeen || !contextSeen {
						t.Errorf("missing malformed-component reply or cursor: error=%t context=%t", errorSeen, contextSeen)
					}
					sendCommand(t, pw, `execute if entity @s[nbt={SelectedItem:{id:"minecraft:stone",count:1}}] run say COMPONENT_UNCHANGED`)
					sendCommand(t, pw, "say COMPONENT_CHECK_END")
					if !structureSaidBB(waitForExactSayBB(t, sink, "COMPONENT_CHECK_END", 10*time.Second), "COMPONENT_UNCHANGED") {
						t.Error("invalid component replaced the stone sentinel")
					}
				})
			}
			bucketID, _ := world.ItemID("cod_bucket")
			for i, tc := range controls {
				t.Run(fmt.Sprintf("control%d", i), func(t *testing.T) {
					sendCommand(t, pw, `item replace entity @s hotbar.0 with minecraft:stone 1`)
					sendCommand(t, pw, `execute if entity @s[nbt={SelectedItem:{id:"minecraft:stone",count:1}}] run say COMPONENT_CONTROL_SEEDED`)
					sendCommand(t, pw, "say COMPONENT_CONTROL_READY")
					if !structureSaidBB(waitForExactSayBB(t, sink, "COMPONENT_CONTROL_READY", 10*time.Second), "COMPONENT_CONTROL_SEEDED") {
						t.Fatal("control stone sentinel not installed")
					}
					sendCommand(t, pw, fmt.Sprintf(`item replace entity @s hotbar.0 with minecraft:cod_bucket[custom_name=%s] 1`, tc.input))
					sendCommand(t, pw, "say COMPONENT_CONTROL_END")
					lines := waitForExactSayBB(t, sink, "COMPONENT_CONTROL_END", 10*time.Second)
					found, success := false, false
					deadline := time.Now().Add(10 * time.Second)
					for !found && time.Now().Before(deadline) {
						for _, line := range lines {
							if key, _, ok := componentArgs(line); ok && key == "commands.item.entity.set.success.single" {
								success = true
							}
							if slot, ok, err := bucketNamePacket(line, 36, bucketID); err != nil {
								t.Fatal(err)
							} else if ok && slot.hasName && reflect.DeepEqual(slot.name, tc.want) {
								found = true
							}
						}
						if !found {
							time.Sleep(20 * time.Millisecond)
							lines = sink.take()
						}
					}
					if !success || !found {
						t.Errorf("accepted name: success=%t slot=%t, want %#v", success, found, tc.want)
					}
				})
			}
		})
	}
}
