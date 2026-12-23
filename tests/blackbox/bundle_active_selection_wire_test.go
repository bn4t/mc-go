//go:build blackbox

package blackbox

import (
	"encoding/json"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestHeldBundleSelectionWireParity(t *testing.T) {
	runEntityReach(t, "BundleActive", func(m *entityReachProbe) {
		t, c := m.t, m.client
		const stack = `minecraft:bundle[bundle_contents=[{id:"minecraft:stone",count:4},{id:"minecraft:dirt",count:3},{id:"minecraft:sand",count:2}]]`
		stone := server.ItemStack{ID: world.ItemIDs["stone"], Count: 4}
		dirt := server.ItemStack{ID: world.ItemIDs["dirt"], Count: 3}
		sand := server.ItemStack{ID: world.ItemIDs["sand"], Count: 2}
		bundle := func(items ...server.ItemStack) server.ItemStack {
			it := server.ItemStack{ID: world.ItemIDs["bundle"], Count: 1}
			if len(items) > 0 {
				data, err := json.Marshal(items)
				if err != nil {
					t.Fatal(err)
				}
				it.Bundle = string(data)
			}
			return it
		}
		slots := map[int32]server.ItemStack{}
		for hand, which := range []string{"weapon.mainhand", "weapon.offhand"} {
			slot := int32(36 + 9*hand)
			movingBorderReply(t, m.command("item replace entity @s "+which+" with "+stack), "commands.item.entity.set.success.single")
			slots[slot] = bundle(stone, dirt, sand)
			v := &crafterMenuViewer{peer: c}
			v.stalePlayerPickup(t, 9, server.ItemStack{}, slots)
			seq := int32(503 + hand)
			selectSecond := func() {
				var selectItem protocol.Buffer
				selectItem.VarInt(slot)
				selectItem.VarInt(1)
				sendChatWirePacket(t, c, server.IDPlayBundleItemSelectedSB, selectItem.Bytes())
			}
			selectSecond()
			var use protocol.Buffer
			use.VarInt(int32(hand))
			use.VarInt(seq)
			use.Float(0)
			use.Float(0)
			sendChatWirePacket(t, c, server.IDPlayUseItemSB, use.Bytes())
			var got []server.ItemStack
			var revisions []int32
			var ack bool
			observe := func(p conformance.Packet) {
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlayBlockChangedAck:
					value, err := r.VarInt()
					if err != nil || value != seq || r.Remaining() != 0 {
						t.Fatalf("unexpected use ack %x", p.Data)
					}
					ack = true
				case server.IDPlayContainerSlot:
					window, a := r.VarInt()
					state, b := r.VarInt()
					index, d := r.Short()
					item, err := readSlotBB(r)
					if a != nil || b != nil || d != nil || err != nil || window != 0 || int32(index) != slot || r.Remaining() != 0 {
						t.Fatalf("%s unexpected slot %x", which, p.Data)
					}
					got = append(got, item)
					revisions = append(revisions, state)
					if len(got) == 1 {
						selectSecond()
					}
				case server.IDPlayContainerContent, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem:
					t.Fatalf("unexpected inventory update %#x", p.ID)
				}
			}
			waitNoteUsePacket(t, m.ctx, c, which+" bundle ejections", func(p conformance.Packet) bool {
				observe(p)
				return ack && len(got) >= 3
			})
			m.query(c.EntityID, observe)
			t.Logf("%s before=%d revisions=%v ack=%t", which, v.state, revisions, ack)
			want := []server.ItemStack{bundle(stone, sand), bundle(stone), bundle()}
			if !slices.Equal(got, want) {
				t.Fatalf("%s expected dirt, sand, then stone to leave the bundle", which)
			}
			for i, state := range revisions {
				if state != (v.state+int32(i)+1)&32767 {
					t.Fatalf("%s use from state %d produced revisions %v", which, v.state, revisions)
				}
			}
			var release protocol.Buffer
			release.VarInt(5)
			release.Position(0, 0, 0)
			release.Byte(0)
			release.VarInt(seq + 10)
			sendChatWirePacket(t, c, server.IDPlayPlayerActionSB, release.Bytes())
			m.query(c.EntityID, nil)
			slots[slot] = bundle()
			(&crafterMenuViewer{peer: c}).stalePlayerPickup(t, 9, server.ItemStack{}, slots)
		}
	})
}
