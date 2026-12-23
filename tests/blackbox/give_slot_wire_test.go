//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Follow both menus on the same connection. A fresh player window starts
// at state 1 and keeps its own counter while the chest is open.
func TestGiveSlotWireParity(t *testing.T) {
	runEntityReach(t, "GrantSlots", func(m *entityReachProbe) {
		t, c := m.t, m.client
		movingBorderReply(t, m.command("gamemode survival"), "commands.gamemode.success.self")
		movingBorderReply(t, m.command("setblock 1 -60 0 chest"), "commands.setblock.success")
		chest := openBundleChest(m, nil)
		item, _ := server.EntityTypeID("item")
		var events []string
		observe := func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlaySpawnEntity:
				spawn, ok := dfDecodeSpawn(p.Data)
				if !ok {
					t.Fatalf("bad spawn %x", p.Data)
				}
				if spawn.typ != item {
					return
				}
				if spawn.x != .5 || spawn.y != -60+float64(float32(1.62))-float64(float32(.3)) || spawn.z != .5 {
					t.Fatalf("grant toss at %v %v %v", spawn.x, spawn.y, spawn.z)
				}
				events = append(events, "toss")
			case 0x75: // 776 sound, registered entity.item.pickup + 1
				if !bytes.HasPrefix(p.Data, []byte{0x90, 0x07}) {
					return
				}
				prefix := []byte{0x90, 0x07, 7, 0, 0, 0, 4, 0xff, 0xff, 0xfe, 0x20, 0, 0, 0, 4, 0x3e, 0x4c, 0xcc, 0xcd}
				if len(p.Data) != 31 || !bytes.HasPrefix(p.Data, prefix) {
					t.Fatalf("pickup source, position or volume %x", p.Data)
				}
				if pitch := math.Float32frombits(binary.BigEndian.Uint32(p.Data[19:])); !(pitch >= .6 && pitch <= 3.4) {
					t.Fatalf("pickup pitch %g", pitch)
				}
				events = append(events, "pickup")
			case server.IDPlayContainerContent, server.IDPlaySetPlayerInventory, server.IDPlaySetCarriedItem:
				t.Fatalf("unexpected inventory packet %#x %x", p.ID, p.Data)
			case server.IDPlayContainerSlot:
				r := protocol.NewPacketReader(p.Data)
				w, e1 := r.VarInt()
				state, e2 := r.VarInt()
				slot, e3 := r.Short()
				it, e4 := readSlotBB(r)
				if e1 != nil || e2 != nil || e3 != nil || e4 != nil || r.Remaining() != 0 {
					t.Fatalf("bad grant slot %x", p.Data)
				}
				events = append(events, fmt.Sprintf("%d/%d slot%d=%dx%d", w, state, slot, it.ID, it.Count))
			case server.IDPlaySystemChatCB:
				if chatKey(p.Data) == "commands.give.success.single" {
					events = append(events, "feedback")
				}
			}
		}
		grant := func(args string, want ...string) {
			t.Helper()
			events = nil
			if err := c.Command("give @s " + args); err != nil {
				t.Fatal(err)
			}
			if err := compactSaveFence(m.ctx, c, "after-grant", observe); err != nil {
				t.Fatal(err)
			}
			// A partial insertion appears on a player tick, which can follow
			// the command fence even with world simulation frozen.
			if len(events) < len(want) && want[len(want)-1] != "feedback" {
				waitNoteUsePacket(t, m.ctx, c, "partial grant slot", func(p conformance.Packet) bool {
					observe(p)
					return len(events) >= len(want)
				})
			}
			m.query(c.EntityID, observe)
			if !slices.Equal(events, want) {
				t.Fatalf("give %s: %v, want %v", args, events, want)
			}
		}
		stone := func(w, state int32, slot, count int) string {
			return fmt.Sprintf("%d/%d slot%d=%dx%d", w, state, slot, world.ItemIDs["stone"], count)
		}
		w, n := chest.window, chest.state
		grant("stone 63", "toss", "pickup", stone(w, n+1, 54, 63), "feedback")
		grant("stone 67", "toss", "pickup", stone(w, n+2, 54, 64), stone(w, n+3, 55, 63),
			"toss", "pickup", stone(w, n+4, 55, 64), stone(w, n+5, 56, 2), "feedback")
		sendChatWirePacket(t, c, server.IDPlayCloseContainerSB, []byte{byte(w)})
		m.query(c.EntityID, nil)
		grant("stone 3", "toss", "pickup", stone(0, 2, 38, 5), "feedback")
		movingBorderReply(t, m.command("item replace entity @s weapon.offhand with stone 63"), "commands.item.entity.set.success.single")
		grant("stone 5", "toss", "pickup", stone(0, 4, 38, 9), stone(0, 5, 45, 64), "feedback")

		// Fill the remaining 33 cells except for one item in the last slot.
		var fill []string
		for i := 0; i < 33; i++ {
			slot := 39 + i
			if i >= 6 {
				slot -= 36
			}
			count := 64
			if i == 32 {
				count = 63
			}
			fill = append(fill, "toss", "pickup", fmt.Sprintf("0/%d slot%d=%dx%d", 6+i, slot, world.ItemIDs["dirt"], count))
		}
		grant("dirt 2111", append(fill, "feedback")...)
		grant("dirt 8", "toss", "feedback", fmt.Sprintf("0/39 slot35=%dx64", world.ItemIDs["dirt"]))
		grant("diamond 7", "toss", "feedback")
		movingBorderReply(t, m.command("gamemode creative"), "commands.gamemode.success.self")
		grant("stick 2", "toss", "pickup", "feedback")
	})
}
