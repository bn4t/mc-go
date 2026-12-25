//go:build blackbox

package blackbox

import (
	"reflect"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Replacing a furnace input can change the cook total. Selecting an
// entry in the same stack must preserve the complete block data.
func TestBundleFurnaceSelectionParity(t *testing.T) {
	withBlockMenuBB(t, nil, func(p *menuBlockProbeBB) {
		t := p.t
		read := func() map[string]any {
			t.Helper()
			args := p.command("data get block 8 -60 8", "commands.data.block.query")
			if len(args) != 4 {
				t.Fatalf("furnace query %v", args)
			}
			rd := snbtReader{s: mobKBComponentTextBB(args[3])}
			value, ok := rd.value().(map[string]any)
			if !ok || rd.truncated {
				t.Fatalf("furnace data %s", rd.s)
			}
			return value
		}
		p.extra = append(p.extra, server.IDPlayContainerSlot, server.IDPlayContainerProperty, server.IDPlaySetCursorItem, server.IDPlaySetPlayerInventory)
		for _, tc := range []struct{ name, stack string }{
			{"iron_ore", `{Slot:0b,id:"minecraft:iron_ore",count:2}`},
			{"blue_bundle", `{Slot:0b,id:"minecraft:blue_bundle",count:1,components:{"minecraft:bundle_contents":[{id:"minecraft:stone",count:4},{id:"minecraft:dirt",count:3}]}}`},
		} {
			p.set("furnace{cooking_total_time:47s,Items:[" + tc.stack + "]}")
			p.open(14)
			before := read()
			items, _ := before["Items"].([]any)
			if len(items) != 1 || before["cooking_total_time"] != float64(47) {
				t.Fatalf("initial data %v", before)
			}
			it, _ := items[0].(map[string]any)
			if it["id"] != "minecraft:"+tc.name || it["Slot"] != float64(0) {
				t.Fatal(it)
			}
			if tc.name == "blue_bundle" {
				components, _ := it["components"].(map[string]any)
				children, _ := components["minecraft:bundle_contents"].([]any)
				if len(children) != 2 {
					t.Fatalf("missing input bundle %v", it)
				}
			}
			p.observe = func(q conformance.Packet) {
				switch q.ID {
				case server.IDPlayContainerSlot, server.IDPlayContainerProperty, server.IDPlaySetCursorItem, server.IDPlaySetPlayerInventory:
					t.Fatalf("unexpected update %02x %x", q.ID, q.Data)
				default:
					p.record(q)
				}
			}
			for _, index := range []int32{1, 1, 2147483647, -1} {
				var b protocol.Buffer
				b.VarInt(0)
				b.VarInt(index)
				sendChatWirePacket(t, p.peer, server.IDPlayBundleItemSelectedSB, b.Bytes())
				p.check("select")
				if after := read(); !reflect.DeepEqual(after, before) {
					t.Fatalf("%s selection %d changed %v to %v", tc.name, index, before, after)
				}
			}
			p.observe = p.record
			p.set("stone")
			p.closed("close")
		}
	})
}
