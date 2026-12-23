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

// An ordinary pickup has no grant sound or command-side broadcast. Compare
// the entire sequence from pairing to removal against the active window.
func TestPickupSlotWireParity(t *testing.T) {
	runEntityReach(t, "PickupSlots", func(m *entityReachProbe) {
		t, c := m.t, m.client
		movingBorderReply(t, m.command("gamemode survival"), "commands.gamemode.success.self")
		movingBorderReply(t, m.command("setblock 1 -60 0 chest"), "commands.setblock.success")
		chest := openBundleChest(m, nil)
		item, _ := server.EntityTypeID("item")
		slot := func(window, state int32, index int16, count int32) []byte {
			var b protocol.Buffer
			b.VarInt(window)
			b.VarInt(state)
			b.Short(index)
			b.VarInt(count)
			b.VarInt(world.ItemIDs["stone"])
			b.VarInt(0)
			b.VarInt(0)
			return b.Bytes()
		}
		summon := func(pos string, count int32) int32 {
			t.Helper()
			cmd := fmt.Sprintf(`summon item %s {Item:{id:"minecraft:stone",count:%d},PickupDelay:0s}`, pos, count)
			if err := c.Command(cmd); err != nil {
				t.Fatal(err)
			}
			var id int32
			waitNoteUsePacket(t, m.ctx, c, "item pairing", func(p conformance.Packet) bool {
				if p.ID != server.IDPlaySpawnEntity {
					return false
				}
				spawn, ok := dfDecodeSpawn(p.Data)
				if !ok {
					t.Fatalf("malformed spawn %x", p.Data)
				}
				if spawn.typ != item {
					return false
				}
				id = spawn.eid
				return true
			})
			return id
		}
		check := func(id, count, left int32, want ...[]byte) {
			t.Helper()
			var took, removed bool
			var n int
			observe := func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlayTakeItem:
					var b protocol.Buffer
					b.VarInt(id)
					b.VarInt(c.EntityID)
					b.VarInt(count)
					if left != 0 || took || !bytes.Equal(p.Data, b.Bytes()) {
						t.Fatalf("pickup animation %x for item %d", p.Data, id)
					}
					took = true
				case server.IDPlayContainerSlot:
					if (left == 0 && !took) || removed || n >= len(want) || !bytes.Equal(p.Data, want[n]) {
						t.Fatalf("pickup x%d slot %d=%x, took=%t removed=%t, expected %x", count, n, p.Data, took, removed, want)
					}
					n++
				case server.IDPlayContainerContent, server.IDPlaySetCarriedItem, server.IDPlaySetPlayerInventory:
					t.Fatalf("unexpected pickup inventory packet %#x %x", p.ID, p.Data)
				case 0x75:
					if bytes.HasPrefix(p.Data, []byte{0x90, 0x07}) {
						t.Fatalf("unexpected pickup sound %x", p.Data)
					}
				case server.IDPlayRemoveEntity:
					var b protocol.Buffer
					b.VarInt(1)
					b.VarInt(id)
					if id != 0 && bytes.Equal(p.Data, b.Bytes()) {
						if !took || removed || n != len(want) {
							t.Fatalf("removed %d after %d/%d slot changes", id, n, len(want))
						}
						removed = true
					}
				}
			}
			waitNoteUsePacket(t, m.ctx, c, "pickup sequence", func(p conformance.Packet) bool {
				observe(p)
				return removed || left > 0 && n == len(want)
			})
			if left > 0 {
				tag := m.query(id, observe)
				stack, _ := tag["Item"].(map[string]any)
				if stack["id"] != "minecraft:stone" || stack["count"] != left {
					t.Fatalf("remaining entity %d: %v", id, stack)
				}
			}
		}
		pickup := func(count int32, want ...[]byte) {
			t.Helper()
			check(summon("~ ~ ~", count), count, 0, want...)
		}
		w, n := chest.window, chest.state
		pickup(63, slot(w, n+1, 54, 63))
		pickup(5, slot(w, n+2, 54, 64), slot(w, n+3, 55, 4))
		sendChatWirePacket(t, c, server.IDPlayCloseContainerSB, []byte{byte(w)})
		m.query(c.EntityID, nil)
		pickup(3, slot(0, 2, 37, 7))
		movingBorderReply(t, m.command("item replace entity @s weapon.offhand with stone 63"), "commands.item.entity.set.success.single")
		pickup(5, slot(0, 4, 37, 11), slot(0, 5, 45, 64))

		// Enter both hit boxes together. Keep the first intermediate
		// count even though the second item immediately fills that cell.
		a := summon("4.5 -60 0.5", 52)
		b := summon("4.6 -60 0.5", 5)
		if err := c.Command("tp @s 4.5 -60 0.5"); err != nil {
			t.Fatal(err)
		}
		check(a, 52, 0, slot(0, 6, 37, 63))
		check(b, 5, 0, slot(0, 7, 37, 64), slot(0, 8, 38, 4))

		// Fill slot 38, then the remaining 33 cells except for one
		// item. A partial pickup leaves a live stack without a take.
		movingBorderReply(t, m.command("give @s stone 60"), "commands.give.success.single")
		movingBorderReply(t, m.command("give @s stone 2111"), "commands.give.success.single")
		check(summon("~ ~ ~", 9), 9, 8, slot(0, 43, 35, 64))
	})
}
