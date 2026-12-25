//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Observe the complete Set Container Slot bodies, including the window,
// state, slot, component count and page encoding. A hidden edit must not
// consume a revision in either the open window or the player inventory.
func TestBookEditMenuWireParity(t *testing.T) {
	withBlockMenuBB(t, nil, func(p *menuBlockProbeBB) {
		t := p.t
		p.extra = append(p.extra, server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem)
		p.observe = func(q conformance.Packet) {
			switch q.ID {
			case server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem:
				p.events = append(p.events, fmt.Sprintf("%02x/%x", q.ID, q.Data))
			default:
				p.record(q)
			}
		}
		for _, slot := range []string{"hotbar.0", "hotbar.1", "weapon.offhand", "inventory.0"} {
			p.command("item replace entity @s "+slot+" with writable_book", "commands.item.entity.set.success.single")
		}
		p.check("install", "14/0002002401e2090000", "14/0003002501e2090000", "14/0004002d01e2090000", "14/0005000901e2090000")
		edit := func(label string, slot int32, page string, sign bool, want ...string) {
			t.Helper()
			var b protocol.Buffer
			b.VarInt(slot)
			if page == "" {
				b.VarInt(0)
			} else {
				b.VarInt(1)
				b.String(page)
			}
			b.Bool(sign)
			if sign {
				b.String("test")
			}
			sendChatWirePacket(t, p.peer, server.IDPlayEditBookSB, b.Bytes())
			p.waitPlayerFrames("MenuTicks", 4)
			p.check(label, want...)
		}
		edit("blank", 0, "", false)
		edit("first", 0, "one", false, "14/0006002401e20901003601036f6e6500")
		edit("repeat", 0, "one", false)
		edit("clear", 0, "", false, "14/0007002401e2090000")
		edit("already clear", 0, "", false)
		p.set("chest")
		p.open(2)
		edit("selected in chest", 0, "two", false, "14/0102003601e209010036010374776f00")
		edit("unselected in chest", 1, "three", false, "14/0103003701e2090100360105746872656500")
		edit("offhand in chest", 40, "four", false)
		edit("main storage excluded", 9, "five", false)
		edit("sign in chest", 1, "signed", true, "14/0104003701e30901003704746573740007436f756e74657200010800067369676e65640001")
		edit("sign offhand in chest", 40, "off", true)
		p.set("stone")
		p.check("show the final offhand", "close1", "14/0008002d01e30901003704746573740007436f756e74657200010800036f66660001")
		edit("visible", 0, "more", false, "14/0009002401e20901003601046d6f726500")
		p.set("crafting_table")
		p.open(12)
		edit("crafting hotbar", 0, "craft", false, "14/0202002501e2090100360105637261667400")
		p.set("stone")
		p.closed("crafting")
		p.set(`lectern[has_book=true]{Book:{id:"minecraft:writable_book",count:1}}`)
		p.open(17)
		edit("lectern hides the hotbar", 0, "hidden", false)
		p.set("stone")
		p.check("show hotbar", "close3", "14/000a002401e209010036010668696464656e00")
		edit("player revision", 0, "after", false, "14/000b002401e2090100360105616674657200")
	})
}
