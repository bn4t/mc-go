//go:build blackbox

package blackbox

import (
	"encoding/hex"
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The creative packet length-prefixes each added component. Verify the
// resulting stack independently of command parsing and owner prediction.
func TestCreativeEquippableParity(t *testing.T) {
	withBlockMenuBB(t, nil, func(p *menuBlockProbeBB) {
		t := p.t
		p.extra = append(p.extra, server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem)
		p.observe = func(q conformance.Packet) {
			switch q.ID {
			case server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem, server.IDPlayContainerContent:
				p.events = append(p.events, fmt.Sprintf("%02x/%x", q.ID, q.Data))
			default:
				p.record(q)
			}
		}
		for i, tc := range equipmentCasesBB {
			if tc.key != "" {
				continue
			}
			data, err := hex.DecodeString(tc.wire)
			if err != nil {
				t.Fatal(err)
			}
			var out protocol.Buffer
			out.Short(36)
			// Reframe the independently measured clientbound bytes. Each of
			// these examples has at most one addition and no nested components.
			r := protocol.NewPacketReader(data)
			count, _ := r.VarInt()
			id, _ := r.VarInt()
			add, _ := r.VarInt()
			remove, _ := r.VarInt()
			out.VarInt(count)
			out.VarInt(id)
			out.VarInt(add)
			out.VarInt(remove)
			if add == 1 {
				kind, err := r.VarInt()
				if err != nil || kind != 32 || remove != 0 {
					t.Fatalf("invalid fixture %d", i)
				}
				out.VarInt(kind)
				out.VarInt(int32(r.Remaining()))
			}
			tail, _ := r.Read(r.Remaining())
			out.Raw(tail)
			sendChatWirePacket(t, p.peer, server.IDPlayCreativeSlotSB, out.Bytes())
			p.waitPlayerFrames("MenuTicks", 2)
			args := p.command("data get entity @s SelectedItem", "commands.data.entity.query")
			if len(args) != 2 {
				t.Fatalf("selected %d: %v", i, args)
			}
			if text := mobKBComponentTextBB(args[1]); text != tc.item {
				t.Errorf("case %d got %s want %s", i, text, tc.item)
			}
			p.check(fmt.Sprint("change ", i))
		}
	})
}
