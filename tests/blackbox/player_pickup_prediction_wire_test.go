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
		click := playerPickupClicks(m, v)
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

type playerPickupClick func(slot int16, button byte, cursor server.ItemStack, predictions []crafterCursorEvent, want ...crafterCursorEvent)

func playerPickupClicks(m *entityReachProbe, v *crafterMenuViewer) playerPickupClick {
	return func(slot int16, button byte, cursor server.ItemStack, predictions []crafterCursorEvent, want ...crafterCursorEvent) {
		m.t.Helper()
		v.sendPredictedClick(m.t, v.state, slot, button, 0, cursor, false, predictions)
		v.checkPlayerPickup(m, slot, server.ItemStack{}, nil, want...)
	}
}

func (v *crafterMenuViewer) checkPlayerPickup(m *entityReachProbe, slot int16, cursor server.ItemStack, full map[int32]server.ItemStack, want ...crafterCursorEvent) {
	t, c := m.t, m.client
	t.Helper()
	// Entity queries share the gameplay stream. A command reply could
	// arrive first and incorrectly make a predicted click look silent.
	n := 0
	wire := newAllayPickupWire(t)
	var drops []server.ItemStack
	player := m.query(c.EntityID, func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlaySpawnEntity:
			wire.observe(p)
			if len(wire.spawns) == len(drops) {
				return
			}
			if n == len(want) || want[n].slot != playerDropEvent {
				t.Fatalf("slot %d unexpected drop at event %d", slot, n)
			}
			drops = append(drops, want[n].stack)
			n++
			return
		case server.IDPlayContainerContent:
			if full == nil || n != len(want) {
				t.Fatalf("slot %d unexpected snapshot %x", slot, p.Data)
			}
			r := protocol.NewPacketReader(p.Data)
			if id, err := r.VarInt(); err != nil || id != 0 {
				t.Fatalf("wrong window %x", p.Data)
			}
			v.readDropMenuSnapshot(t, r, 46, cursor, full)
			full = nil
			return
		case server.IDPlayContainerSlot, server.IDPlaySetCarriedItem, server.IDPlaySetPlayerInventory:
		default:
			return
		}
		if n == len(want) {
			t.Fatalf("slot %d unexpected packet %#x %x", slot, p.ID, p.Data)
		}
		if want[n].slot == playerDropEvent {
			t.Fatalf("slot %d expected drop before packet %#x %x", slot, p.ID, p.Data)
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
	for i, drop := range drops {
		checkPlayerThrow(m, player, wire.spawns[i], drop)
	}
	if full != nil {
		t.Fatalf("slot %d missing snapshot", slot)
	}
	if n != len(want) {
		t.Fatalf("slot %d received %d of %d corrections", slot, n, len(want))
	}
}

func TestPlayerCraftResultWireParity(t *testing.T) {
	runEntityReach(t, "ResultSense", func(m *entityReachProbe) {
		t := m.t
		movingBorderReply(t, m.command("gamemode survival"), "commands.gamemode.success.self")
		v := &crafterMenuViewer{peer: m.client, state: 1}
		put := func(args string) {
			t.Helper()
			movingBorderReply(t, m.command("item replace entity @s hotbar."+args), "commands.item.entity.set.success.single")
			v.state++
		}
		for _, args := range []string{"0 with oak_planks 2", "1 with oak_planks 3", "2 with oak_planks", "3 with oak_planks", "4 with stick 63"} {
			put(args)
		}
		type event = crafterCursorEvent
		click := playerPickupClicks(m, v)
		empty := server.ItemStack{}
		item := func(name string, n int32) server.ItemStack {
			return server.ItemStack{ID: world.ItemIDs[name], Count: n}
		}
		plank := func(n int32) server.ItemStack { return item("oak_planks", n) }
		stick := func(n int32) server.ItemStack { return item("stick", n) }
		button := item("oak_button", 1)
		pressure := item("oak_pressure_plate", 1)
		table := item("crafting_table", 1)
		place := func(from, to int16, it, result server.ItemStack) {
			t.Helper()
			click(from, 0, it, []event{{from, empty}})
			click(to, 0, empty, []event{{to, it}}, event{0, result})
		}

		click(0, 0, empty, nil)
		place(36, 1, plank(2), button)
		place(37, 3, plank(3), stick(4))
		// The whole output must fit the cursor. Neither a rejected take nor
		// an invalid pickup button may consume inputs or change the revision.
		click(40, 0, stick(63), []event{{40, empty}})
		click(0, 0, stick(63), nil)
		click(40, 0, empty, []event{{40, stick(63)}})
		click(0, 2, empty, nil)
		click(0, 0, stick(4), []event{{1, plank(1)}, {3, plank(2)}}, event{0, stick(4)}, event{0, stick(4)})
		click(0, 1, empty, nil, event{0, button}, event{0, button}, event{1, empty}, event{3, plank(1)}, event{-1, stick(8)})
		click(0, 0, stick(8), nil)
		click(36, 0, empty, []event{{36, stick(8)}})
		click(0, 1, empty, nil, event{0, empty}, event{3, empty}, event{-1, button})
		click(37, 0, empty, nil, event{37, button})

		// Stale clicks still publish each intermediate recipe before the
		// authoritative snapshot. The four sticks are on the cursor.
		place(38, 1, plank(1), button)
		place(39, 3, plank(1), stick(4))
		slots := map[int32]server.ItemStack{36: stick(8), 37: button, 40: stick(63)}
		v.sendPredictedClick(t, -1, 0, 0, 0, empty, false, nil)
		v.checkPlayerPickup(m, 0, stick(4), slots, event{0, button}, event{0, empty})
		click(0, 0, empty, []event{{0, stick(4)}, {13, stick(4)}}, event{0, empty}, event{13, empty}, event{-1, stick(4)})
		click(38, 0, empty, []event{{38, stick(4)}})
		slots[38] = stick(4)

		for i, result := range []server.ItemStack{button, pressure, empty, table} {
			put("7 with oak_planks")
			place(43, int16(i+1), plank(1), result)
		}
		// The fifth result packet corrects the deliberately wrong prediction.
		click(0, 0, empty, []event{{0, stick(4)}}, event{0, empty}, event{0, pressure}, event{0, button}, event{0, empty}, event{0, empty}, event{1, empty}, event{2, empty}, event{3, empty}, event{4, empty}, event{-1, table})
		slots[9] = table
		v.stalePlayerPickup(t, 9, empty, slots)
		put("7 with oak_log")
		place(43, 2, item("oak_log", 1), plank(4))
		click(0, 1, empty, nil, event{0, empty}, event{2, empty}, event{-1, plank(4)})
		slots[10] = plank(4)
		v.stalePlayerPickup(t, 10, empty, slots)
	})
}

func TestStockPlayerCraftResultWireParity(t *testing.T) {
	runEntityReach(t, "StockProbe", func(m *entityReachProbe) {
		movingBorderReply(m.t, m.command("gamemode survival"), "commands.gamemode.success.self")
		for _, args := range []string{"0 with oak_planks 2", "1 with oak_planks 3"} {
			movingBorderReply(m.t, m.command("item replace entity @s hotbar."+args), "commands.item.entity.set.success.single")
		}
		v := &crafterMenuViewer{peer: m.client, state: 3}
		click := playerPickupClicks(m, v)
		type event = crafterCursorEvent
		empty := server.ItemStack{}
		plank := func(n int32) server.ItemStack { return server.ItemStack{ID: world.ItemIDs["oak_planks"], Count: n} }
		sticks := server.ItemStack{ID: world.ItemIDs["stick"], Count: 4}
		eight := server.ItemStack{ID: world.ItemIDs["stick"], Count: 8}
		button := server.ItemStack{ID: world.ItemIDs["oak_button"], Count: 1}

		click(36, 0, plank(2), []event{{36, empty}})
		click(1, 0, empty, []event{{1, plank(2)}}, event{0, button})
		click(37, 0, plank(3), []event{{37, empty}})
		click(3, 0, empty, []event{{3, plank(3)}}, event{0, sticks})
		// The unmodified client predicts an empty output on every take.
		// The first two takes need one correction after both previews.
		click(0, 0, sticks, []event{{0, empty}, {1, plank(1)}, {3, plank(2)}}, event{0, sticks}, event{0, sticks}, event{0, sticks})
		click(0, 1, eight, []event{{0, empty}, {1, empty}, {3, plank(1)}}, event{0, button}, event{0, button}, event{0, button})
		click(36, 0, empty, []event{{36, eight}})
		click(0, 1, button, []event{{0, empty}, {3, empty}}, event{0, empty})
		click(37, 0, empty, []event{{37, button}})
		v.stalePlayerPickup(m.t, 9, empty, map[int32]server.ItemStack{36: eight, 37: button})
	})
}
