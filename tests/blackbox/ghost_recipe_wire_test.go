package blackbox

import (
	"bytes"
	"context"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestGhostRecipeWireParity(t *testing.T) {
	const name = "GhostRecipeWire"
	const ghost = 0x3f
	const tableRecipe = 318
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	table, ok := world.ItemID("crafting_table")
	if !ok {
		t.Fatal("missing crafting table registry entry")
	}
	var want protocol.Buffer
	want.VarInt(0) // player inventory window
	want.VarInt(1) // shaped display
	want.VarInt(2)
	want.VarInt(2)
	want.VarInt(4)
	for range 4 {
		want.VarInt(6) // tag slot
		want.String("minecraft:planks")
	}
	want.VarInt(5) // result stack slot
	want.VarInt(table)
	want.VarInt(1)
	want.VarInt(0)
	want.VarInt(0)
	want.VarInt(4) // station item slot
	want.VarInt(table)

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "gamemode survival")
			capturePlayCommand(t, peer, "clear @s")
			capturePlayCommand(t, peer, "recipe take @s minecraft:crafting_table")
			place := func(window int32, all bool, ids ...int32) []conformance.Packet {
				t.Helper()
				var body protocol.Buffer
				body.VarInt(window)
				body.VarInt(tableRecipe)
				body.Bool(all)
				sendChatWirePacket(t, peer, server.IDPlayPlaceRecipeSB, body.Bytes())
				// The game-rule request and placement run on the Play listener.
				sendChatWirePacket(t, peer, server.IDPlayClientStatusSB, []byte{2})
				ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
				defer cancel()
				var packets []conformance.Packet
				for {
					p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
						return p.ID == ghost || p.ID == server.IDPlayGameRuleValuesCB || p.ID == server.IDPlayDisconnect || slices.Contains(ids, p.ID)
					})
					if err != nil || p.ID == server.IDPlayDisconnect {
						t.Fatalf("placement receipt: packet %#x, error %v", p.ID, err)
					}
					if p.ID == server.IDPlayGameRuleValuesCB {
						return packets
					}
					packets = append(packets, p)
				}
			}
			if got := place(0, false); len(got) != 0 {
				t.Errorf("locked recipe emitted ghosts %v", got)
			}
			granted := false
			for _, p := range capturePlayCommand(t, peer, "recipe give @s minecraft:crafting_table", server.IDPlayRecipeBookAdd) {
				if p.ID != server.IDPlayRecipeBookAdd {
					continue
				}
				r := protocol.NewPacketReader(p.Data)
				count, countErr := r.VarInt()
				id, idErr := r.VarInt()
				granted = countErr == nil && idErr == nil && count == 1 && id == tableRecipe
			}
			if !granted {
				t.Fatal("recipe grant did not supply the expected display ID")
			}
			if got := place(1, false); len(got) != 0 {
				t.Errorf("wrong window emitted ghosts %v", got)
			}
			capturePlayCommand(t, peer, "item replace entity @s hotbar.0 with minecraft:oak_planks 3")
			for _, all := range []bool{false, true} {
				if got := place(0, all); len(got) != 1 || !bytes.Equal(got[0].Data, want.Bytes()) {
					t.Errorf("insufficient planks, shift=%v: ghosts %v, want one body %x", all, got, want.Bytes())
				}
			}
			var feedback []string
			for _, p := range capturePlayCommand(t, peer, "data get entity @s Inventory") {
				feedback = append(feedback, chatTextBlackbox(t, p.Data))
			}
			if !slices.Contains(feedback, "commands.data.entity.query"+name+"count3Slot0bidminecraft:oak_planks") {
				t.Errorf("expected three planks still in the hotbar, got feedback %v", feedback)
			}
			capturePlayCommand(t, peer, "item replace entity @s hotbar.0 with minecraft:oak_planks 4")
			sawResult := false
			for _, p := range place(0, false, server.IDPlayContainerSlot) {
				if p.ID == ghost {
					t.Errorf("craftable placement emitted a ghost body %x", p.Data)
					continue
				}
				r := protocol.NewPacketReader(p.Data)
				window, windowErr := r.VarInt()
				_, stateErr := r.VarInt()
				slot, slotErr := r.Short()
				if windowErr != nil || stateErr != nil || slotErr != nil {
					t.Fatalf("bad container slot header %x", p.Data)
				}
				if window == 0 && slot == 0 {
					item, err := readSlotBB(r)
					sawResult = sawResult || err == nil && item.ID == table && item.Count == 1 && r.Remaining() == 0
				}
			}
			if !sawResult {
				t.Error("craftable placement never filled the result slot")
			}
		})
	}
}
