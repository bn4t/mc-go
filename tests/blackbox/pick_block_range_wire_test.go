package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPickBlockInteractionRangeWireParity(t *testing.T) {
	const name = "PickBlockRange"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "gamemode creative")
			capturePlayCommand(t, peer, "setblock 0 69 0 stone")
			capturePlayCommand(t, peer, "setblock 3 70 0 stone")
			capturePlayCommand(t, peer, "setblock 8 70 0 stone")
			capturePlayCommand(t, peer, "tp @s 0.5 70 0.5 0 0", server.IDPlaySyncPos)
			capturePlayCommand(t, peer, "clear @s", server.IDPlayContainerSlot, server.IDPlaySetHeldItemCB)
			pick := func(x int32) {
				t.Helper()
				var request protocol.Buffer
				request.Position(x, 70, 0)
				request.Bool(false)
				sendChatWirePacket(t, peer, server.IDPlayPickItemFromBlockSB, request.Bytes())
			}
			assertSilent := func() {
				t.Helper()
				for _, p := range capturePlayCommand(t, peer, "version", server.IDPlaySetHeldItemCB, server.IDPlayContainerSlot) {
					if p.ID == server.IDPlaySetHeldItemCB || p.ID == server.IDPlayContainerSlot {
						t.Fatalf("out-of-range block pick sent packet %#x body %x", p.ID, p.Data)
					}
				}
			}
			pick(8)
			assertSilent()
			capturePlayCommand(t, peer, "attribute @s minecraft:block_interaction_range base set 0")
			pick(3)
			assertSilent()
			capturePlayCommand(t, peer, "attribute @s minecraft:block_interaction_range base set 8")
			pick(8)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlaySetHeldItemCB })
			if err != nil || !bytes.Equal(p.Data, []byte{0}) {
				t.Fatalf("raised-range pick selected slot %x: %v", p.Data, err)
			}
			p, err = peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayContainerSlot })
			if err != nil {
				t.Fatal(err)
			}
			r := protocol.NewPacketReader(p.Data)
			window, e1 := r.VarInt()
			_, e2 := r.VarInt()
			slot, e3 := r.Short()
			stack, e4 := readSlotBB(r)
			if e1 != nil || e2 != nil || e3 != nil || e4 != nil || r.Remaining() != 0 ||
				window != 0 || slot != 36 || stack.Count != 1 || stack.ID != server.ItemStone {
				t.Fatalf("raised-range pick slot body %x", p.Data)
			}
		})
	}
}
