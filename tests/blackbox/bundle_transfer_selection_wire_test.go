//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Selection is absent from the wire stack. Extract once after moving
// each bundle to tell whether the new slot retained that selection.
func TestBundleSelectionTransferWireParity(t *testing.T) {
	runEntityReach(t, "MoveBundle", func(m *entityReachProbe) {
		t, c := m.t, m.client
		movingBorderReply(t, m.command("setblock 1 -60 0 chest"), "commands.setblock.success")
		const stack = `minecraft:bundle[bundle_contents=[{id:"minecraft:stone",count:4},{id:"minecraft:dirt",count:3}]]`
		stone := server.ItemStack{ID: world.ItemIDs["stone"], Count: 4}
		dirt := server.ItemStack{ID: world.ItemIDs["dirt"], Count: 3}
		bundle := func(items ...server.ItemStack) server.ItemStack {
			return expectedBundleStack(t, "bundle", items...)
		}
		slots := map[int32]server.ItemStack{}
		for i := range 3 {
			slots[int32(i)] = bundle(stone, dirt)
			movingBorderReply(t, m.command(fmt.Sprintf("item replace block 1 -60 0 container.%d with %s", i, stack)), "commands.item.block.set.success")
		}
		v := openBundleChest(m, slots)
		empty := server.ItemStack{}
		click := func(slot int16, button byte, mode int32, carried server.ItemStack) {
			t.Helper()
			v.sendPredictedClick(t, (v.state-1)&32767, slot, button, mode, empty, false, nil)
			full := 0
			m.query(c.EntityID, func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlayContainerContent:
					r := protocol.NewPacketReader(p.Data)
					id, err := r.VarInt()
					if err != nil || id != v.window {
						t.Fatal("unexpected snapshot")
					}
					v.readDropMenuSnapshot(t, r, 63, carried, slots)
					full++
				case server.IDPlayContainerSlot, server.IDPlaySetCursorItem, server.IDPlayContainerClose:
					t.Fatalf("unexpected packet %#x during stale click", p.ID)
				}
			})
			if full != 1 {
				t.Fatalf("snapshot count %d", full)
			}
		}
		for _, tc := range []struct {
			label    string
			from, to int16
			mode     int32
			keep     bool
		}{
			{"pickup", 0, 10, 0, false},
			{"hotbar swap", 1, 54, 2, true},
			{"quick move", 2, 62, 1, true},
		} {
			t.Logf("move %s from %d to %d", tc.label, tc.from, tc.to)
			var b protocol.Buffer
			b.VarInt(int32(tc.from))
			b.VarInt(1)
			sendChatWirePacket(t, c, server.IDPlayBundleItemSelectedSB, b.Bytes())
			delete(slots, int32(tc.from))
			if tc.mode == 0 {
				click(tc.from, 0, 0, bundle(stone, dirt))
				slots[int32(tc.to)] = bundle(stone, dirt)
				click(tc.to, 0, 0, empty)
			} else {
				slots[int32(tc.to)] = bundle(stone, dirt)
				click(tc.from, 0, tc.mode, empty)
			}
			extracted, rest := stone, dirt
			if tc.keep {
				extracted, rest = dirt, stone
			}
			slots[int32(tc.to)] = bundle(rest)
			click(tc.to, 1, 0, extracted)
			slots[int32(tc.to)] = bundle(extracted, rest)
			click(tc.to, 0, 0, empty)
		}
	})
}
