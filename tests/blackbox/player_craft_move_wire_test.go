//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

type playerCraftMover struct {
	*entityReachProbe
	*crafterMenuViewer
}

func newPlayerCraftMover(m *entityReachProbe) playerCraftMover {
	movingBorderReply(m.t, m.command("gamemode survival"), "commands.gamemode.success.self")
	return playerCraftMover{m, &crafterMenuViewer{peer: m.client, state: 1}}
}

func (v playerCraftMover) put(args string) {
	v.t.Helper()
	movingBorderReply(v.t, v.command("item replace entity @s "+args), "commands.item.entity.set.success.single")
	v.state++
}

func (v playerCraftMover) move(slot int16, button byte, cursor server.ItemStack, predictions []crafterCursorEvent, want ...crafterCursorEvent) {
	v.t.Helper()
	v.sendPredictedClick(v.t, v.state, slot, button, 1, cursor, false, predictions)
	v.checkPlayerPickup(v.entityReachProbe, slot, server.ItemStack{}, nil, want...)
}

func (v playerCraftMover) staleMove(slot int16, slots map[int32]server.ItemStack, want ...crafterCursorEvent) {
	v.t.Helper()
	v.sendPredictedClick(v.t, -1, slot, 1, 1, server.ItemStack{}, false, nil)
	v.checkPlayerPickup(v.entityReachProbe, slot, server.ItemStack{}, slots, want...)
}

func craftMoveStack(name string, n int32) server.ItemStack {
	return server.ItemStack{ID: world.ItemIDs[name], Count: n}
}

func TestPlayerCraftQuickMoveWireParity(t *testing.T) {
	runEntityReach(t, "QuickCraft", func(m *entityReachProbe) {
		t := m.t
		v := newPlayerCraftMover(m)
		click := playerPickupClicks(m, v.crafterMenuViewer)
		type event = crafterCursorEvent
		empty := server.ItemStack{}
		plank := func(n int32) server.ItemStack { return craftMoveStack("oak_planks", n) }
		stick := func(n int32) server.ItemStack { return craftMoveStack("stick", n) }
		button := craftMoveStack("oak_button", 1)
		quartz := craftMoveStack("quartz", 5)
		place := func(slot int16, args string, it, preview server.ItemStack) {
			t.Helper()
			v.put("hotbar.0 with " + args)
			click(36, 0, it, []event{{36, empty}})
			click(slot, 0, empty, []event{{slot, it}}, event{0, preview})
		}
		v.move(0, 0, empty, nil)
		place(1, "oak_planks 2", plank(2), button)
		place(3, "oak_planks 3", plank(3), stick(4))
		v.put("hotbar.4 with stick 62")
		v.put("inventory.26 with stick 61")
		v.put("hotbar.1 with quartz 5")
		click(37, 0, quartz, []event{{37, empty}})
		v.move(0, 2, empty, nil, event{-1, quartz})

		// Merge before using the last hotbar cell. The remaining plank
		// offers a different recipe and requires a second click.
		v.move(0, 0, empty, nil, event{0, stick(4)}, event{0, stick(4)}, event{0, button}, event{0, button},
			event{1, empty}, event{3, plank(1)}, event{35, stick(64)}, event{40, stick(64)}, event{44, stick(3)}, event{-1, quartz})
		v.move(0, 1, quartz, []event{{0, empty}, {3, empty}, {43, button}}, event{0, empty})
		click(37, 0, empty, []event{{37, quartz}})

		// A stale shift still emits all 18 result previews, then one
		// snapshot showing the split across two new stacks.
		place(1, "oak_log 18", craftMoveStack("oak_log", 18), plank(4))
		slots := map[int32]server.ItemStack{35: stick(64), 37: quartz, 40: stick(64), 41: plank(8), 42: plank(64), 43: button, 44: stick(3)}
		var previews []event
		for range 17 {
			previews = append(previews, event{0, plank(4)})
		}
		v.staleMove(0, slots, append(previews, event{0, empty})...)
		place(2, "oak_log 2", craftMoveStack("oak_log", 2), plank(4))
		v.move(0, 0, empty, nil, event{0, plank(4)}, event{0, empty}, event{2, empty}, event{41, plank(16)})

		// Grid inputs enter storage in the opposite direction. A merge
		// in a later slot still wins over an earlier empty slot.
		place(2, "oak_planks 2", plank(2), button)
		place(4, "oak_planks 2", plank(2), stick(4))
		slots[0], slots[2], slots[41] = button, plank(2), plank(18)
		v.staleMove(4, slots, event{0, button})
		v.move(2, 0, empty, nil, event{0, empty}, event{2, empty}, event{41, plank(20)})
		place(3, "oak_log 2", craftMoveStack("oak_log", 2), plank(4))
		v.move(3, 1, empty, nil, event{0, empty}, event{3, empty}, event{9, craftMoveStack("oak_log", 2)})
	})
}

func TestPlayerCraftQuickMoveOverflowParity(t *testing.T) {
	runEntityReach(t, "ShiftOverflow", func(m *entityReachProbe) {
		t := m.t
		v := newPlayerCraftMover(m)
		click := playerPickupClicks(m, v.crafterMenuViewer)
		type event = crafterCursorEvent
		empty := server.ItemStack{}
		log := func(n int32) server.ItemStack { return craftMoveStack("oak_log", n) }
		plank := func(n int32) server.ItemStack { return craftMoveStack("oak_planks", n) }
		m.command("scoreboard objectives add making minecraft.crafted:minecraft.oak_planks")
		m.command("scoreboard objectives add thrown minecraft.dropped:minecraft.oak_planks")
		v.put("hotbar.0 with oak_log 6")
		click(36, 0, log(6), []event{{36, empty}})
		click(1, 0, empty, []event{{1, log(6)}}, event{0, plank(4)})
		// Fill the slots directly. A grant leaves temporary item entities
		// in the frozen world, interfering with the no-drop control.
		slots := map[int32]server.ItemStack{0: plank(4), 1: log(6)}
		for i := int32(9); i <= 44; i++ {
			name := fmt.Sprintf("inventory.%d", i-9)
			if i >= 36 {
				name = fmt.Sprintf("hotbar.%d", i-36)
			}
			v.put(name + " with stone 64")
			slots[i] = craftMoveStack("stone", 64)
		}
		v.move(0, 0, empty, nil)
		v.staleMove(0, slots)
		// Only four of six logs can leave the grid. No preview until
		// the slot empties, even when a different amount is left.
		v.put("inventory.1 with oak_log 63")
		v.put("hotbar.3 with oak_log 61")
		v.move(1, 0, empty, nil, event{1, log(2)}, event{10, log(64)}, event{39, log(64)})
		slots[1], slots[10], slots[39] = log(2), log(64), log(64)
		v.move(1, 1, empty, nil)
		v.staleMove(1, slots)
		noteUseCondition(t, m.movingBorderDriver, "unless entity @e[type=item]")
		itemType, _ := server.EntityTypeID("item")

		// A partially accepted result consumes one log. The drop
		// separates preview packets from corrections or a snapshot.
		partial := func(stale bool, dropCount int32) {
			t.Helper()
			state := v.state
			if stale {
				state = -1
			}
			v.sendPredictedClick(t, state, 0, 0, 1, empty, false, nil)
			var dropped int32
			step := 0
			m.query(m.client.EntityID, func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlayContainerSlot:
					if step != 0 && (stale || (step != 2 && step != 3)) {
						t.Fatalf("step %d unexpected slot %x", step, p.Data)
					}
					slot := map[int]int32{0: 0, 2: 1, 3: 32}[step]
					var b protocol.Buffer
					b.VarInt(0)
					v.state++
					b.VarInt(v.state)
					b.Short(int16(slot))
					writePlainInventoryStack(&b, slots[slot])
					if !bytes.Equal(p.Data, b.Bytes()) {
						t.Fatalf("step %d got %x want %x", step, p.Data, b.Bytes())
					}
				case server.IDPlaySpawnEntity:
					spawn, ok := dfDecodeSpawn(p.Data)
					if !ok || step != 1 || spawn.typ != itemType || spawn.x != .5 || spawn.z != .5 || spawn.y != -60+float64(float32(1.62))-float64(float32(.3)) {
						t.Fatalf("step %d spawn %+v", step, spawn)
					}
					dropped = spawn.eid
				case server.IDPlayContainerContent:
					if !stale || step != 2 {
						t.Fatalf("step %d snapshot %x", step, p.Data)
					}
					r := protocol.NewPacketReader(p.Data)
					if id, err := r.VarInt(); err != nil || id != 0 {
						t.Fatalf("bad window %x", p.Data)
					}
					v.readDropMenuSnapshot(t, r, 46, empty, slots)
				case server.IDPlaySetCarriedItem, server.IDPlaySetPlayerInventory:
					t.Fatalf("step %d unexpected packet %#x %x", step, p.ID, p.Data)
				default:
					return
				}
				step++
			})
			if (stale && step != 3) || (!stale && step != 4) {
				t.Fatalf("ended on step %d", step)
			}
			tag := m.query(dropped, nil)
			if !heldNoteHeadStackIs(allayPickupGroundStack(tag), "minecraft:oak_planks", dropCount) || tag["PickupDelay"] != int16(40) || tag["Thrower"] != nil || tag["Owner"] != nil {
				t.Fatalf("overflow tag %v", tag)
			}
		}
		v.put("inventory.23 with oak_planks 62")
		slots[1], slots[32] = log(1), plank(64)
		partial(false, 2)
		v.staleMove(0, slots)
		noteUseCondition(t, m.movingBorderDriver, "if score @s making matches 2")
		v.put("inventory.22 with oak_planks 61")
		slots[0], slots[1], slots[31] = empty, empty, plank(64)
		partial(true, 1)
		noteUseCondition(t, m.movingBorderDriver, "if score @s making matches 5")
		noteUseCondition(t, m.movingBorderDriver, "unless score @s thrown matches 0..")
	})
}

func TestStockPlayerCraftQuickMoveWireParity(t *testing.T) {
	runEntityReach(t, "StockProbe", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		for _, args := range []string{"0 with oak_planks 2", "1 with oak_planks 3", "2 with oak_log 18"} {
			v.put("hotbar." + args)
		}
		type event = crafterCursorEvent
		click := playerPickupClicks(m, v.crafterMenuViewer)
		empty := server.ItemStack{}
		plank := func(n int32) server.ItemStack { return craftMoveStack("oak_planks", n) }
		log := func(n int32) server.ItemStack { return craftMoveStack("oak_log", n) }
		sticks := craftMoveStack("stick", 4)
		eight := craftMoveStack("stick", 8)
		button := craftMoveStack("oak_button", 1)

		// The stock client predicts just the first craft of each batch.
		click(36, 0, plank(2), []event{{36, empty}})
		click(1, 0, empty, []event{{1, plank(2)}}, event{0, button})
		click(37, 0, plank(3), []event{{37, empty}})
		click(3, 0, empty, []event{{3, plank(3)}}, event{0, sticks})
		v.move(0, 0, empty, []event{{0, empty}, {1, plank(1)}, {3, plank(2)}, {44, sticks}},
			event{0, sticks}, event{0, sticks}, event{0, button}, event{0, button}, event{0, button},
			event{1, empty}, event{3, plank(1)}, event{44, eight})
		v.move(3, 0, empty, []event{{9, plank(1)}, {3, empty}}, event{0, empty})
		click(38, 0, log(18), []event{{38, empty}})
		click(2, 0, empty, []event{{2, log(18)}}, event{0, plank(4)})
		var updates []event
		for range 17 {
			updates = append(updates, event{0, plank(4)})
		}
		updates = append(updates, event{0, empty}, event{2, empty}, event{9, plank(64)}, event{43, plank(9)})
		v.move(0, 0, empty, []event{{0, empty}, {2, log(17)}, {9, plank(5)}}, updates...)
		v.staleMove(0, map[int32]server.ItemStack{9: plank(64), 43: plank(9), 44: eight})
	})
}
