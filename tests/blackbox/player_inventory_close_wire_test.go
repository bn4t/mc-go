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

// Keep one inventory through several closes. Returned stacks use player
// inventory indices immediately, then menu indices on the next broadcast.
func TestPlayerInventoryCloseWireParity(t *testing.T) {
	runEntityReach(t, "ClosePlayer", func(m *entityReachProbe) {
		t, c := m.t, m.client
		movingBorderReply(t, m.command("gamemode survival"), "commands.gamemode.success.self")
		m.command("scoreboard objectives add close_clock minecraft.custom:minecraft.play_time")
		m.command("scoreboard objectives setdisplay sidebar close_clock")
		v := &crafterMenuViewer{peer: c, state: 1}
		slots := map[int32]server.ItemStack{}
		empty := server.ItemStack{}
		stack := func(name string, count int32) server.ItemStack {
			return server.ItemStack{ID: world.ItemIDs[name], Count: count}
		}
		put := func(index int32, name string, count int32) {
			t.Helper()
			target := fmt.Sprintf("hotbar.%d", index-36)
			if index == 45 {
				target = "weapon.offhand"
			}
			cmd := fmt.Sprintf("item replace entity @s %s with %s %d", target, name, count)
			movingBorderReply(t, m.command(cmd), "commands.item.entity.set.success.single")
			slots[index] = stack(name, count)
			v.state++
		}
		type update struct {
			index int32
			it    server.ItemStack
		}
		slotBody := func(index int32) []byte {
			var b protocol.Buffer
			b.VarInt(0)
			v.state++
			b.VarInt(v.state)
			b.Short(int16(index))
			writePlainInventoryStack(&b, slots[index])
			return b.Bytes()
		}
		click := func(index int16, cursor server.ItemStack, previews int) {
			t.Helper()
			v.sendPredictedClick(t, -1, index, 0, 0, empty, false, nil)
			full := false
			m.query(c.EntityID, func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlayContainerSlot:
					if full || previews == 0 || !bytes.Equal(p.Data, slotBody(0)) {
						t.Fatalf("click %d unexpected result %x", index, p.Data)
					}
					previews--
				case server.IDPlayContainerContent:
					if full || previews != 0 {
						t.Fatalf("click %d repeated snapshot or missing %d previews", index, previews)
					}
					r := protocol.NewPacketReader(p.Data)
					if id, err := r.VarInt(); err != nil || id != 0 {
						t.Fatalf("wrong window %x", p.Data)
					}
					v.readDropMenuSnapshot(t, r, 46, cursor, slots)
					full = true
				case server.IDPlaySetPlayerInventory, server.IDPlaySetCarriedItem:
					t.Fatalf("stale click %d extra packet %#x %x", index, p.ID, p.Data)
				}
			})
			if !full {
				t.Fatalf("click %d missing player snapshot", index)
			}
		}
		itemType, _ := server.EntityTypeID("item")
		var overflow int32
		closeMenu := func(id int32, returns []update, dirty []int32, cursor bool) {
			t.Helper()
			var want []conformance.Packet
			for _, u := range returns {
				var b protocol.Buffer
				b.VarInt(u.index)
				writePlainInventoryStack(&b, u.it)
				want = append(want, conformance.Packet{ID: server.IDPlaySetPlayerInventory, Data: b.Bytes()})
			}
			for _, index := range dirty {
				want = append(want, conformance.Packet{ID: server.IDPlayContainerSlot, Data: slotBody(index)})
			}
			if cursor {
				want = append(want, conformance.Packet{ID: server.IDPlaySetCarriedItem, Data: []byte{0}})
			}
			var b protocol.Buffer
			b.VarInt(id)
			sendChatWirePacket(t, c, server.IDPlayCloseContainerSB, b.Bytes())
			n := 0
			observe := func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlaySpawnEntity:
					spawn, ok := dfDecodeSpawn(p.Data)
					if !ok {
						t.Fatalf("malformed spawn %x", p.Data)
					}
					if spawn.typ == itemType {
						if overflow != 0 || n != 0 || spawn.x != .5 || spawn.z != .5 || spawn.y != -60+float64(float32(1.62))-float64(float32(.3)) {
							t.Fatalf("unexpected return drop %+v", spawn)
						}
						overflow = spawn.eid
					}
				case server.IDPlayContainerClose, server.IDPlaySetPlayerInventory, server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetCarriedItem:
					if n >= len(want) || p.ID != want[n].ID || !bytes.Equal(p.Data, want[n].Data) {
						t.Fatalf("close %d packet %d = %#x %x, want %+v", id, n, p.ID, p.Data, want)
					}
					n++
				}
			}
			m.query(c.EntityID, observe)
			if n < len(returns) {
				t.Fatalf("only %d/%d immediate returns", n, len(returns))
			}
			// Keep observing past the next menu broadcast, including for empty closes.
			for range 2 {
				waitNoteUsePacket(t, m.ctx, c, "close player frame", func(p conformance.Packet) bool {
					observe(p)
					if p.ID != server.IDPlayUpdateScore {
						return false
					}
					r := protocol.NewPacketReader(p.Data)
					holder, _ := r.String()
					obj, _ := r.String()
					return holder == c.Username() && obj == "close_clock"
				})
			}
			if n != len(want) {
				t.Fatalf("close %d missing %+v", id, want[n:])
			}
		}

		put(36, "oak_planks", 2)
		put(37, "oak_planks", 3)
		put(38, "quartz", 5)
		planks := func(n int32) server.ItemStack { return stack("oak_planks", n) }
		quartz := stack("quartz", 5)
		slots[36] = empty
		click(36, planks(2), 0)
		slots[1], slots[0] = planks(2), stack("oak_button", 1)
		click(1, empty, 1)
		slots[37] = empty
		click(37, planks(3), 0)
		slots[3], slots[0] = planks(3), stack("stick", 4)
		click(3, empty, 1)
		slots[38] = empty
		click(38, quartz, 0)
		slots[0], slots[1], slots[3] = empty, empty, empty
		slots[36], slots[37] = quartz, planks(5)
		closeMenu(0, []update{{0, quartz}, {1, planks(2)}, {1, planks(5)}}, []int32{0, 1, 3, 36, 37}, true)
		closeMenu(0, nil, nil, false)
		click(9, empty, 0)

		put(36, "stone", 63)
		put(37, "stone", 61)
		put(45, "stone", 62)
		put(38, "stone", 9)
		stone := func(n int32) server.ItemStack { return stack("stone", n) }
		slots[38] = empty
		click(38, stone(9), 0)
		slots[36], slots[37], slots[38], slots[45] = stone(64), stone(64), stone(3), stone(64)
		closeMenu(-1, []update{{0, stone(64)}, {40, stone(64)}, {1, stone(64)}, {2, stone(3)}}, []int32{36, 37, 38, 45}, true)
		click(9, empty, 0)

		// Exercise a no-recipe grid with no cursor at close. Removing
		// the input produces two previews even when both are empty.
		put(39, "dirt", 2)
		dirt := stack("dirt", 2)
		slots[39] = empty
		click(39, dirt, 0)
		slots[4] = dirt
		click(4, empty, 1)
		slots[4] = empty
		click(4, dirt, 2)
		slots[4] = dirt
		click(4, empty, 1)
		slots[4], slots[39] = empty, dirt
		closeMenu(0, []update{{3, dirt}}, []int32{4, 39}, false)
		click(9, empty, 0)
		if overflow != 0 {
			t.Fatal("unnecessary item drop during inventory return")
		}

		// With all storage occupied the cursor instead becomes a live
		// item. A no-op click on an empty input checks the final state.
		put(39, "diamond", 5)
		slots[39] = empty
		click(39, stack("diamond", 5), 0)
		movingBorderReply(t, m.command("give @s stone 61"), "commands.give.success.single")
		movingBorderReply(t, m.command("give @s dirt 2112"), "commands.give.success.single")
		v.state += 34
		slots[38] = stone(64)
		for i := int32(9); i < 45; i++ {
			if slots[i].Empty() {
				slots[i] = stack("dirt", 64)
			}
		}
		closeMenu(0, nil, nil, true)
		if overflow == 0 {
			t.Fatal("full inventory lost the cursor item")
		}
		tag := m.query(overflow, nil)
		if !heldNoteHeadStackIs(allayPickupGroundStack(tag), "minecraft:diamond", 5) || tag["PickupDelay"] != int16(40) || tag["Thrower"] != nil || tag["Owner"] != nil {
			t.Fatalf("close overflow tag %v", tag)
		}
		click(1, empty, 0)
	})
}

func writePlainInventoryStack(b *protocol.Buffer, it server.ItemStack) {
	b.VarInt(it.Count)
	if !it.Empty() {
		b.VarInt(it.ID)
		b.VarInt(0)
		b.VarInt(0)
	}
}
