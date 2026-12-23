//go:build blackbox

package blackbox

import (
	"bytes"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestPlayerPickupPredictionWireParity(t *testing.T) {
	runEntityReach(t, "PickupPredict", func(m *entityReachProbe) {
		t, c := m.t, m.client
		movingBorderReply(t, m.command("gamemode survival"), "commands.gamemode.success.self")
		for _, args := range []string{"hotbar.0 with oak_planks 2", "hotbar.1 with oak_planks 3", "hotbar.2 with quartz 5"} {
			movingBorderReply(t, m.command("item replace entity @s "+args), "commands.item.entity.set.success.single")
		}
		v := &crafterMenuViewer{peer: c, state: 4}
		type event = crafterCursorEvent
		click := func(slot int16, button byte, cursor server.ItemStack, predictions []event, want ...event) {
			t.Helper()
			v.sendPredictedClick(t, v.state, slot, button, 0, cursor, false, predictions)
			// Entity queries share the gameplay stream. A command reply could
			// arrive first and incorrectly make a predicted click look silent.
			n := 0
			m.query(c.EntityID, func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlayContainerSlot, server.IDPlaySetCarriedItem, server.IDPlaySetPlayerInventory, server.IDPlayContainerContent:
				default:
					return
				}
				if n == len(want) {
					t.Fatalf("slot %d unexpected packet %#x %x", slot, p.ID, p.Data)
				}
				var b protocol.Buffer
				id := int32(server.IDPlaySetCarriedItem)
				if want[n].slot >= 0 {
					id = server.IDPlayContainerSlot
					v.state++
					b.VarInt(0)
					b.VarInt(v.state)
					b.Short(want[n].slot)
				}
				writePlainInventoryStack(&b, want[n].stack)
				if p.ID != id || !bytes.Equal(p.Data, b.Bytes()) {
					t.Fatalf("slot %d correction %d: %#x %x, want %#x %x", slot, n, p.ID, p.Data, id, b.Bytes())
				}
				n++
			})
			if n != len(want) {
				t.Fatalf("slot %d received %d of %d corrections", slot, n, len(want))
			}
		}
		empty := server.ItemStack{}
		plank := func(n int32) server.ItemStack { return server.ItemStack{ID: world.ItemIDs["oak_planks"], Count: n} }
		quartz := server.ItemStack{ID: world.ItemIDs["quartz"], Count: 5}
		stick := server.ItemStack{ID: world.ItemIDs["stick"], Count: 4}
		button := server.ItemStack{ID: world.ItemIDs["oak_button"], Count: 1}

		// The five clicks from the stock 26.2 client. Only the two recipe
		// previews change the state, even though five stacks move.
		click(36, 0, plank(2), []event{{36, empty}})
		click(1, 0, empty, []event{{1, plank(2)}}, event{0, button})
		click(37, 0, plank(3), []event{{37, empty}})
		click(3, 0, empty, []event{{3, plank(3)}}, event{0, stick})
		click(38, 0, quartz, []event{{38, empty}})
		click(38, 0, empty, []event{{38, quartz}})

		// A split that leaves ingredients has one preview. Emptying the
		// input has two, before the input and cursor corrections.
		click(1, 1, plank(1), []event{{1, plank(1)}}, event{0, stick})
		click(37, 0, empty, []event{{37, plank(1)}})
		click(1, 0, empty, nil, event{0, button}, event{0, button}, event{1, empty}, event{-1, plank(1)})
		click(37, 0, empty, []event{{37, plank(3)}, {40, plank(1)}, {11, plank(2)}}, event{11, empty}, event{37, plank(2)}, event{40, empty})
		click(36, 0, plank(1), []event{{36, empty}}, event{-1, empty})
		click(37, 0, plank(2), []event{{37, empty}})
		click(1, 0, empty, []event{{1, plank(2)}, {0, empty}}, event{0, stick}, event{0, stick})
		click(38, 0, empty, nil, event{38, empty}, event{-1, quartz})
		click(1, 1, empty, nil, event{0, empty}, event{1, quartz}, event{-1, plank(2)})
		click(1, 2, plank(2), nil)
		v.stalePlayerPickup(t, 9, empty, map[int32]server.ItemStack{1: quartz, 3: plank(3), 9: plank(2)})
	})
}
