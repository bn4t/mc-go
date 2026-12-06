package blackbox

import (
	"context"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestContainerSlotStateIDsWireParity(t *testing.T) {
	const name = "SlotRevisionWire"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "gamemode creative")
			capturePlayCommand(t, peer, "tp @s 0.5 -60 0.5 0 0", server.IDPlaySyncPos)
			capturePlayCommand(t, peer, "setblock 1 -60 0 minecraft:chest")
			capturePlayCommand(t, peer, "item replace entity @s hotbar.0 with minecraft:stone 3")
			var use protocol.Buffer
			use.VarInt(0)
			use.Position(1, -60, 0)
			use.VarInt(1)
			use.Float(0.5)
			use.Float(1)
			use.Float(0.5)
			use.Bool(false)
			use.Bool(false)
			use.VarInt(1)
			sendChatWirePacket(t, peer, server.IDPlayUseItemOnSB, use.Bytes())
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			wait := func(id int32) conformance.Packet {
				t.Helper()
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id || p.ID == server.IDPlayDisconnect })
				if err != nil || p.ID != id {
					t.Fatalf("%s missed packet %#x: got %#x, error %v", target.addr, id, p.ID, err)
				}
				return p
			}
			open := wait(server.IDPlayOpenScreen)
			window, err := protocol.NewPacketReader(open.Data).VarInt()
			if err != nil || window <= 0 {
				t.Fatalf("invalid window %x: %v", open.Data, err)
			}
			content := wait(server.IDPlayContainerContent)
			r := protocol.NewPacketReader(content.Data)
			initialWindow, idErr := r.VarInt()
			initialState, stateErr := r.VarInt()
			if idErr != nil || stateErr != nil || initialWindow != window {
				t.Fatalf("invalid initial contents %x", content.Data)
			}
			var click protocol.Buffer
			click.VarInt(window)
			click.VarInt(initialState)
			click.Short(54)
			click.Byte(0)
			click.VarInt(1) // quick move from the first hotbar slot into the chest
			click.VarInt(0)
			click.VarInt(0)
			sendChatWirePacket(t, peer, server.IDPlayClickContainerSB, click.Bytes())
			type update struct {
				index    int16
				revision int32
			}
			var updates []update
			for _, p := range capturePlayCommand(t, peer, "version", server.IDPlayContainerSlot) {
				if p.ID != server.IDPlayContainerSlot {
					continue
				}
				r := protocol.NewPacketReader(p.Data)
				id, idErr := r.VarInt()
				revision, revisionErr := r.VarInt()
				index, indexErr := r.Short()
				if idErr != nil || revisionErr != nil || indexErr != nil || id != window {
					t.Fatalf("invalid set-slot header %x", p.Data)
				}
				updates = append(updates, update{index, revision})
			}
			want := []update{{0, initialState + 1}, {54, initialState + 2}}
			if !slices.Equal(updates, want) {
				t.Errorf("quick-move slot revisions %v, want %v", updates, want)
			}
		})
	}
}
