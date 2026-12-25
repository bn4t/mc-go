//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"reflect"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Compare the same commands and book edits on one connection while
// changing client-side preferences. Keep a normal and forced particle
// in each row so server distance and display flags stay distinct.
func TestPlayPreferencesParity(t *testing.T) {
	withBlockMenuBB(t, nil, func(p *menuBlockProbeBB) {
		t := p.t
		particles := server.LatestVersion().IDs.PlayLevelParticles
		p.extra = append(p.extra, particles, server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem)
		var expected []byte
		var id int32
		p.observe = func(q conformance.Packet) {
			switch q.ID {
			case particles, server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem:
				if q.ID != id || expected == nil || !bytes.Equal(q.Data, expected) {
					t.Fatalf("packet %#x %x, want %#x %x", q.ID, q.Data, id, expected)
				}
				expected = nil
			default:
				p.record(q)
			}
		}
		verify := func(label string) {
			t.Helper()
			p.waitPlayerFrames("MenuTicks", 3)
			p.check(label)
			if expected != nil {
				t.Fatalf("missing %s %#x %x", label, id, expected)
			}
		}
		for i, info := range []clientInformationWire{
			{locale: "en_us", colors: 1, filter: 0, particles: 0},
			{locale: "de_de", colors: 0, filter: 1, particles: 1},
			{locale: "🙂🙂🙂🙂🙂🙂🙂🙂", colors: 2, filter: 3, particles: 2},
			{locale: "en_us", colors: 0, filter: 0, particles: 0},
		} {
			t.Logf("preferences %d locale %s", i, info.locale)
			info.view, info.hand, info.listing = 4, 1, 1
			sendChatWirePacket(t, p.peer, server.IDPlayClientInfoSB, info.encode())
			verify("settings")
			packets := capturePlayCommand(t, p.peer, `tellraw @s {"text":"Ink","color":"red","bold":true}`, p.extra...)
			if len(packets) != 1 || packets[0].ID != server.IDPlaySystemChatCB {
				t.Fatalf("tellraw packets %v", packets)
			}
			r := protocol.NewPacketReader(packets[0].Data)
			content, a := r.UnnamedTag()
			overlay, b := r.Bool()
			if a != nil || b != nil || overlay || r.Remaining() != 0 || !reflect.DeepEqual(content, map[string]any{"text": "Ink", "color": "red", "bold": int8(1)}) {
				t.Fatalf("styled chat %x", packets[0].Data)
			}

			for _, mode := range []string{"normal", "force"} {
				var body protocol.Buffer
				body.Bool(mode == "force")
				body.Bool(false)
				body.Double(8.5)
				body.Double(-59)
				body.Double(6.5)
				body.Float(.125)
				body.Float(.25)
				body.Float(.5)
				body.Float(.75)
				body.Int(7)
				body.VarInt(69) // smoke
				id, expected = particles, body.Bytes()
				p.command("particle minecraft:smoke 8.5 -59 6.5 0.125 0.25 0.5 0.75 7 "+mode+" @s", "commands.particle.success")
				verify(mode)
			}

			id = server.IDPlayContainerSlot
			revision := byte(2 + 2*i)
			expected = []byte{0, revision, 0, 36, 1, 0xe2, 9, 0, 0}
			p.command("item replace entity @s hotbar.0 with writable_book", "commands.item.entity.set.success.single")
			verify("blank book")
			var edit, signed protocol.Buffer
			page := fmt.Sprintf("Ink %d", i)
			edit.VarInt(0)
			edit.VarInt(1)
			edit.String(page)
			edit.Bool(true)
			edit.String("Blue")
			signed.Raw([]byte{0, revision + 1, 0, 36, 1, 0xe3, 9, 1, 0, 55})
			signed.String("Blue")
			signed.Bool(false)
			signed.String("Counter")
			signed.VarInt(0)
			signed.VarInt(1)
			if err := nbt.WriteUnnamed(&signed, page); err != nil {
				t.Fatal(err)
			}
			signed.Bool(false)
			signed.Bool(true)
			expected = signed.Bytes()
			sendChatWirePacket(t, p.peer, server.IDPlayEditBookSB, edit.Bytes())
			verify("signed book")
		}
	})
}
