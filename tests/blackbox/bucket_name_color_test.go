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

// TestBucketInvalidColorCommandParity verifies failures without relying on a
// previous slot value and checks that unrelated custom data is not validated.
func TestBucketInvalidColorCommandParity(t *testing.T) {
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("ColorProbe")}, nil)
	defer tg.cleanup()
	cases := []struct{ input, message string }{
		{`{text:"Tide",color:"notacolor"}`, "Invalid color name: notacolor"},
		{`{text:"Tide",color:"RED"}`, "Invalid color name: RED"},
		{`{text:"Tide",color:"reset"}`, "Invalid color name: reset"},
		{`{text:"Tide",color:"#"}`, "Invalid color value: #"},
		{`{text:"Tide",color:"#ffffffff"}`, "Invalid color value: #ffffffff"},
		{`{text:"Tide",color:"#1000000"}`, "Color value out of range: #1000000"},
		{`{text:"Tide",color:"#-1"}`, "Color value out of range: #-1"},
		{`{text:"Tide",color:5}`, "Not a string"},
		{`{text:"Tide",color:[]}`, "Not a string"},
		{`{text:"Tide",hover_event:{action:"show_text",value:{text:"Fin",color:"notacolor"}}}`, "Invalid color name: notacolor"},
		{`{text:"Tide",hover_event:{action:"show_entity",id:"cod",uuid:[I;1,2,3,4],name:{text:"Fin",color:"notacolor"}}}`, "Invalid color name: notacolor"},
		{`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_name:{text:"Fin",color:"notacolor"}}}}`, `Invalid color name: notacolor missed input: {custom_name:{color:"notacolor",text:"Fin"}}`},
		{`{translate:"example.missing",with:[{text:"Fin",color:"notacolor"}]}`, `Failed to parse either. First: Failed to parse either. First: Not a string; Second: Not a list: {translate:"example.missing",with:[{color:"notacolor",text:"Fin"}]}; Second: No matching codec found`},
		{`{selector:"@a",separator:{text:"Fin",color:"notacolor"}}`, `Failed to parse either. First: Failed to parse either. First: Not a string; Second: Not a list: {selector:"@a",separator:{color:"notacolor",text:"Fin"}}; Second: No matching codec found`},
	}
	controls := []struct {
		input string
		want  any
	}{
		{`{nbt:"Health",entity:"@s",separator:{text:"Fin",color:"notacolor"}}`, map[string]any{"nbt": "Health", "entity": "@s"}},
		{`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_data:{color:"notacolor"}}}}`, map[string]any{"text": "Tide", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{"minecraft:custom_data": map[string]any{"color": "notacolor"}}}}},
		{`{text:"Tide",color:"#f"}`, map[string]any{"text": "Tide", "color": "#00000F"}},
		{`{text:"Tide",color:"red"}`, map[string]any{"text": "Tide", "color": "red"}},
	}
	for _, leg := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(leg.name, func(t *testing.T) {
			c, pr, pw := joinPlayBlackbox(t, leg.addr, "ColorProbe")
			defer c.Close()
			awaitPlayReadyBlackbox(t, leg.name, c, pr, pw)
			sink := newChatSinkTP(pr, pw)
			for i, tc := range cases {
				t.Run(fmt.Sprintf("case%d", i), func(t *testing.T) {
					sendCommand(t, pw, `item replace entity @s hotbar.0 with minecraft:stone 1`)
					sendCommand(t, pw, `execute if entity @s[nbt={SelectedItem:{id:"minecraft:stone",count:1}}] run say COLOR_SEEDED`)
					sendCommand(t, pw, "say COLOR_READY")
					if !structureSaidBB(waitForExactSayBB(t, sink, "COLOR_READY", 10*time.Second), "COLOR_SEEDED") {
						t.Fatal("stone sentinel not installed")
					}
					command := fmt.Sprintf(`item replace entity @s hotbar.0 with minecraft:cod_bucket[custom_name=%s] 1`, tc.input)
					sendCommand(t, pw, command)
					sendCommand(t, pw, "say COLOR_END")
					lines := waitForExactSayBB(t, sink, "COLOR_END", 10*time.Second)
					errorSeen, contextSeen := false, false
					for _, line := range lines {
						if key, args, ok := componentArgs(line); ok && key == "arguments.item.component.malformed" && reflect.DeepEqual(args, []any{"minecraft:custom_name", tc.message}) {
							errorSeen = true
						}
						if tree, ok := componentTree(line, true); ok && !structureSaidBB([]string{line}, "COLOR_END") {
							contextSeen = contextSeen || tree == timeGrammarContextBB(command, strings.Index(command, tc.input))
						}
					}
					if !errorSeen || !contextSeen {
						t.Errorf("missing malformed-color reply or cursor: error=%t context=%t", errorSeen, contextSeen)
					}
					sendCommand(t, pw, `execute if entity @s[nbt={SelectedItem:{id:"minecraft:stone",count:1}}] run say COLOR_UNCHANGED`)
					sendCommand(t, pw, "say COLOR_CHECK_END")
					if !structureSaidBB(waitForExactSayBB(t, sink, "COLOR_CHECK_END", 10*time.Second), "COLOR_UNCHANGED") {
						t.Error("invalid color replaced the stone sentinel")
					}
				})
			}
			bucketID, _ := world.ItemID("cod_bucket")
			for i, tc := range controls {
				t.Run(fmt.Sprintf("control%d", i), func(t *testing.T) {
					sendCommand(t, pw, `item replace entity @s hotbar.0 with minecraft:stone 1`)
					sendCommand(t, pw, `execute if entity @s[nbt={SelectedItem:{id:"minecraft:stone",count:1}}] run say COLOR_CONTROL_SEEDED`)
					sendCommand(t, pw, "say COLOR_CONTROL_READY")
					if !structureSaidBB(waitForExactSayBB(t, sink, "COLOR_CONTROL_READY", 10*time.Second), "COLOR_CONTROL_SEEDED") {
						t.Fatal("control stone sentinel not installed")
					}
					sendCommand(t, pw, fmt.Sprintf(`item replace entity @s hotbar.0 with minecraft:cod_bucket[custom_name=%s] 1`, tc.input))
					sendCommand(t, pw, "say COLOR_CONTROL_END")
					lines := waitForExactSayBB(t, sink, "COLOR_CONTROL_END", 10*time.Second)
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
