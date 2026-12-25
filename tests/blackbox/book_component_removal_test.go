//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// These stacks all have an empty page list or no visible pages. Only
// removing the default component from a writable book disables edits.
func TestRemovedBookComponentParity(t *testing.T) {
	withBlockMenuBB(t, nil, func(p *menuBlockProbeBB) {
		t := p.t
		p.extra = append(p.extra, server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem, server.IDPlayContainerProperty, server.IDPlayOpenBook)
		p.observe = func(q conformance.Packet) {
			switch q.ID {
			case server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem, server.IDPlayContainerProperty, server.IDPlayOpenBook, server.IDPlayContainerContent:
				p.events = append(p.events, fmt.Sprintf("%02x/%x", q.ID, q.Data))
			default:
				p.record(q)
			}
		}
		const absent = "01e209000136"
		const normal = "01e2090000"
		const signed = "01e309010037047365616c0007436f756e74657200010800046e6f74650001"
		removed := map[string]any{"!minecraft:writable_book_content": map[string]any{}}
		stack := func(slot int, name string, components map[string]any) map[string]any {
			m := map[string]any{"Slot": float64(slot), "id": "minecraft:" + name, "count": float64(1)}
			if components != nil {
				m["components"] = components
			}
			return m
		}
		expected := []any{stack(0, "writable_book", removed), stack(1, "writable_book", nil), stack(2, "stone", nil), stack(3, "writable_book", nil), stack(4, "written_book", nil)}
		check := func(label string, want ...string) {
			t.Helper()
			p.waitPlayerFrames("MenuTicks", 3)
			args := p.command("data get entity @s Inventory", "commands.data.entity.query")
			if len(args) != 2 {
				t.Fatalf("inventory query %v", args)
			}
			r := snbtReader{s: mobKBComponentTextBB(args[1])}
			if v := r.value(); r.truncated || !reflect.DeepEqual(v, expected) {
				t.Fatalf("%s inventory %s want %#v", label, r.s, expected)
			}
			p.check(label, want...)
		}
		for i, item := range []string{"writable_book[!writable_book_content]", "writable_book", "stone[!writable_book_content]", "writable_book[writable_book_content={pages:[]}]", "written_book[!written_book_content]"} {
			p.command(fmt.Sprintf("item replace entity @s hotbar.%d with %s", i, item), "commands.item.entity.set.success.single")
		}
		check("installed", "14/00020024"+absent, "14/00030025"+normal, "14/0004002601010000", "14/00050027"+normal, "14/0006002801e3090000")
		edit := func(slot int32, sign bool) {
			var b protocol.Buffer
			b.VarInt(slot)
			b.VarInt(1)
			b.String("note")
			b.Bool(sign)
			if sign {
				b.String("seal")
			}
			sendChatWirePacket(t, p.peer, server.IDPlayEditBookSB, b.Bytes())
		}
		reject := func(slot int32) {
			t.Helper()
			edit(slot, false)
			check("refuse edit")
			edit(slot, true)
			check("refuse signature")
		}
		reject(0)
		sendChatWirePacket(t, p.peer, server.IDPlayCreativeSlotSB, []byte{0, 37, 1, 0xe2, 9, 0, 1, 54})
		expected[1] = stack(1, "writable_book", removed)
		check("creative removal")
		reject(1)
		sendChatWirePacket(t, p.peer, server.IDPlayCreativeSlotSB, []byte{0, 37, 1, 0xe2, 9, 0, 0})
		expected[1] = stack(1, "writable_book", nil)
		check("restore")
		edit(1, true)
		expected[1] = stack(1, "written_book", map[string]any{"minecraft:written_book_content": map[string]any{
			"pages": []any{map[string]any{"raw": "note"}}, "author": "Counter", "title": map[string]any{"raw": "seal"}, "resolved": float64(1),
		}})
		check("sign restored", "14/00070025"+signed)
		p.set(`chest{Items:[{Slot:0b,id:"minecraft:writable_book",count:1,components:{"!minecraft:writable_book_content":{}}}]}`)
		args := p.command("data get block 8 -60 8", "commands.data.block.query")
		if len(args) != 4 {
			t.Fatalf("chest query %v", args)
		}
		rd := snbtReader{s: mobKBComponentTextBB(args[3])}
		data, _ := rd.value().(map[string]any)
		if rd.truncated || !reflect.DeepEqual(data["Items"], []any{expected[0]}) {
			t.Fatal(rd.s)
		}
		sendMenuUseBB(p.combatClock, 8, 8, 0, 1)
		// One chest stack, the other 26 slots, main storage, five populated
		// hotbar slots, four empty slots and the cursor.
		contents := absent + strings.Repeat("00", 53) + absent + signed + "01010000" + normal + "01e3090000" + strings.Repeat("00", 5)
		p.check("open", "open1=2", "12/01013f"+contents, "ack1")
		p.set("stone")
		p.check("retire", "close1")
		p.set(`lectern[has_book=true]{Book:{id:"minecraft:writable_book",count:1,components:{"!minecraft:writable_book_content":{}}}}`)
		sendMenuUseBB(p.combatClock, 8, 8, 0, 2)
		p.check("unreadable", "open2=17", "12/020101"+absent+"00", "13/020000ffff", "close2", "ack2")
	})
}
