//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Pin the accepted UTF-16 boundaries as well as the count. A signed
// page is a text component, unlike the editable page's protocol string.
func TestBookEditBoundariesParity(t *testing.T) {
	withBlockMenuBB(t, nil, func(p *menuBlockProbeBB) {
		t := p.t
		p.extra = append(p.extra, server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem)
		var body []byte
		p.observe = func(q conformance.Packet) {
			switch q.ID {
			case server.IDPlayContainerSlot:
				if body == nil {
					t.Fatalf("unexpected slot %x", q.Data[:min(len(q.Data), 24)])
				}
				if !bytes.Equal(q.Data, body) {
					pos := 0
					for pos < len(body) && pos < len(q.Data) && q.Data[pos] == body[pos] {
						pos++
					}
					t.Fatalf("slot lengths %d/%d differ at %d got %x want %x", len(q.Data), len(body), pos, q.Data[pos:min(len(q.Data), pos+20)], body[pos:min(len(body), pos+20)])
				}
				body = nil
			case server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem:
				t.Fatalf("unexpected packet %02x", q.ID)
			default:
				p.record(q)
			}
		}
		expect := func(label string) {
			t.Helper()
			p.waitPlayerFrames("MenuTicks", 4)
			p.check(label)
			if body != nil {
				t.Fatalf("missing %s slot", label)
			}
		}
		pages := make([]string, 100)
		for i := range pages {
			pages[i] = fmt.Sprintf("p%02d", i)
		}
		pages[0] = strings.Repeat("😀", 512)
		pages[1] = strings.Repeat("雪", 1024)
		pages[2] = "zero\x00newline\nquote\""
		pages[3] = ""
		pages[99] = "end"
		title := strings.Repeat("😀", 16)
		send := func(slot int32, sign bool) {
			var b protocol.Buffer
			b.VarInt(slot)
			b.VarInt(int32(len(pages)))
			for _, page := range pages {
				b.String(page)
			}
			b.Bool(sign)
			if sign {
				b.String(title)
			}
			sendChatWirePacket(t, p.peer, server.IDPlayEditBookSB, b.Bytes())
		}
		body = []byte{0, 2, 0, 44, 1, 0xe2, 9, 0, 0}
		p.command("item replace entity @s hotbar.8 with writable_book", "commands.item.entity.set.success.single")
		expect("setup")
		for _, slot := range []int32{-2147483648, -1, 9, 39, 41, 2147483647} {
			send(slot, false)
			expect("out of range")
		}
		var raw protocol.Buffer
		raw.Raw([]byte{0, 3, 0, 44, 1, 0xe2, 9, 1, 0, 54, 100})
		for _, page := range pages {
			raw.String(page)
			raw.Bool(false)
		}
		body = raw.Bytes()
		send(8, false)
		expect("100 pages")
		send(8, false)
		expect("unchanged")
		p.command("gamemode spectator", "commands.gamemode.success.self")
		p.check("spectator")
		var signed protocol.Buffer
		signed.Raw([]byte{0, 4, 0, 44, 1, 0xe3, 9, 1, 0, 55})
		signed.String(title)
		signed.Bool(false)
		signed.String("Counter")
		signed.VarInt(0)
		signed.VarInt(100)
		for _, page := range pages {
			if err := nbt.WriteUnnamed(&signed, page); err != nil {
				t.Fatal(err)
			}
			signed.Bool(false)
		}
		signed.Bool(true)
		body = signed.Bytes()
		send(8, true)
		expect("signature")
		send(8, false)
		expect("already signed")
	})
}
