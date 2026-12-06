package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestHeldSlotCancelsMainHandUseWireParity(t *testing.T) {
	const name = "HeldUseWire"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "gamemode creative")
			capturePlayCommand(t, peer, "item replace entity @s hotbar.0 with minecraft:bow")
			capturePlayCommand(t, peer, "item replace entity @s hotbar.1 with minecraft:stone")
			capturePlayCommand(t, peer, "tp @s 0.5 70 0.5 0 0", server.IDPlaySyncPos)
			selectSlot := func(slot int16) {
				t.Helper()
				var request protocol.Buffer
				request.Short(slot)
				sendChatWirePacket(t, peer, server.IDPlayHeldChangeSB, request.Bytes())
			}
			start := func(sequence int32) {
				t.Helper()
				var request protocol.Buffer
				request.VarInt(0)
				request.VarInt(sequence)
				request.Float(0)
				request.Float(0)
				sendChatWirePacket(t, peer, server.IDPlayUseItemSB, request.Bytes())
				// Both servers must accumulate enough ticks for the release to
				// spawn an arrow when the draw survives the slot requests.
				time.Sleep(450 * time.Millisecond)
			}
			release := func() {
				t.Helper()
				var request protocol.Buffer
				request.VarInt(5)
				request.Position(0, 0, 0)
				request.Byte(0)
				request.VarInt(0)
				sendChatWirePacket(t, peer, server.IDPlayPlayerActionSB, request.Bytes())
			}
			arrowType, _ := server.EntityTypeID("arrow")
			isArrow := func(p conformance.Packet) bool {
				if p.ID != server.IDPlaySpawnEntity {
					return false
				}
				r := protocol.NewPacketReader(p.Data)
				_, _ = r.VarInt()
				_, _ = r.UUID()
				kind, err := r.VarInt()
				return err == nil && kind == arrowType
			}
			selectSlot(0)
			start(1)
			selectSlot(1)
			selectSlot(0)
			release()
			for _, p := range capturePlayCommand(t, peer, "version", server.IDPlaySpawnEntity) {
				if isArrow(p) {
					t.Fatalf("release spawned an arrow after main-hand deselection: %x", p.Data)
				}
			}
			start(2)
			selectSlot(-1)
			selectSlot(9)
			selectSlot(0)
			release()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if _, err := peer.WaitPacket(ctx, isArrow); err != nil {
				t.Fatalf("invalid and unchanged selections interrupted the draw: %v", err)
			}
		})
	}
}
