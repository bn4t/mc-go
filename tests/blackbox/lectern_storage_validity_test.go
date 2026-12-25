//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// Each 776 menu here has one book slot and no player slots. The slot
// bytes below are the observed counts, item IDs and component patches.
// A readable component can be present independently of a book item ID.
func TestLecternStorageValidityParity(t *testing.T) {
	withBlockMenuBB(t, nil, func(v *menuBlockProbeBB) {
		v.extra = append(v.extra, server.IDPlayContainerSlot, server.IDPlayContainerProperty)
		v.observe = func(q conformance.Packet) {
			switch q.ID {
			case server.IDPlayContainerContent, server.IDPlayContainerSlot, server.IDPlayContainerProperty:
				if len(q.Data) == 0 || int32(q.Data[0]) != v.seq {
					v.t.Fatalf("wrong window for %02x: %x, want %d", q.ID, q.Data, v.seq)
				}
				v.events = append(v.events, fmt.Sprintf("%02x/%x", q.ID, q.Data[1:]))
			default:
				v.record(q)
			}
		}
		for _, tc := range []struct {
			name, block, slot string
			page              int16
			readable          bool
		}{
			{"empty", `lectern[has_book=true]`, "00", 0, false},
			{"normal", `lectern[has_book=true]{Book:{id:"minecraft:writable_book",count:1}}`, "01e2090000", -1, true},
			{"written", `lectern[has_book=true]{Book:{id:"minecraft:written_book",count:1}}`, "01e3090000", -1, false},
			{"patch", `lectern[has_book=true]{Book:{id:"minecraft:writable_book",count:1,components:{"minecraft:writable_book_content":{pages:["p","b"]}}},Page:1}`, "01e20901003602017000016200", 1, true},
			{"page", `lectern[has_book=true]{Book:{id:"minecraft:written_book",count:1,components:{"minecraft:written_book_content":{title:"Live",author:"Shelf",pages:["Leaf"]}}}}`, "01e309010037044c69766500055368656c6600010800044c6561660001", 0, true},
			{"stick", `lectern[has_book=true]{Book:{id:"minecraft:stick",count:1}}`, "01ce070000", -1, false},
			{"pages", `lectern[has_book=true]{Book:{id:"minecraft:stick",count:1,components:{"minecraft:writable_book_content":{pages:["page"]}}}}`, "01ce0701003601047061676500", 0, true},
		} {
			v.set(tc.block)
			v.seq++
			sendMenuUseBB(v.combatClock, 8, 8, 0, v.seq)
			closeEvent := fmt.Sprintf("close%d", v.seq)
			want := []string{fmt.Sprintf("open%d=17", v.seq), "12/0101" + tc.slot + "00", fmt.Sprintf("13/0000%04x", uint16(tc.page))}
			if !tc.readable {
				want = append(want, closeEvent)
			}
			v.check(tc.name+" open", append(want, fmt.Sprintf("ack%d", v.seq))...)
			if tc.readable {
				v.command("data remove block 8 -60 8 Book", "commands.data.block.modified")
				// State 2, slot 0, empty stack, followed by a page reset only
				// when the viewer previously saw a different page.
				want = []string{"14/02000000"}
				if tc.page != -1 {
					want = append(want, "13/0000ffff")
				}
				v.check(tc.name+" remove book", append(want, closeEvent)...)
			}
			v.set("stone")
			v.check(tc.name + " cleanup")
		}
	})
}
