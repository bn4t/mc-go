package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestContainerWindowIDsWireParity(t *testing.T) {
	const actorName, observerName = "WindowCounter", "OtherCounter"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actorName, observerName)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			actor := openChatTestPeer(t, target.addr, actorName)
			observer := openChatTestPeer(t, target.addr, observerName)
			for _, peer := range []*conformance.PlayClient{actor, observer} {
				capturePlayCommand(t, peer, "gamemode creative")
				capturePlayCommand(t, peer, "tp @s 0.5 -60 0.5 0 0", server.IDPlaySyncPos)
			}
			capturePlayCommand(t, actor, "setblock 1 -60 0 minecraft:chest")
			openAndClose := func(peer *conformance.PlayClient, sequence, want int32) {
				t.Helper()
				var hit protocol.Buffer
				hit.VarInt(0)
				hit.Position(1, -60, 0)
				hit.VarInt(1)
				hit.Float(0.5)
				hit.Float(1)
				hit.Float(0.5)
				hit.Bool(false)
				hit.Bool(false)
				hit.VarInt(sequence)
				sendChatWirePacket(t, peer, server.IDPlayUseItemOnSB, hit.Bytes())
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				wait := func(id int32) conformance.Packet {
					t.Helper()
					p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id || p.ID == server.IDPlayDisconnect })
					if err != nil || p.ID != id {
						t.Fatalf("%s opening %d missed packet %#x: got %#x, error %v", peer.Username(), sequence, id, p.ID, err)
					}
					return p
				}
				open := wait(server.IDPlayOpenScreen)
				r := protocol.NewPacketReader(open.Data)
				window, windowErr := r.VarInt()
				menu, menuErr := r.VarInt()
				if windowErr != nil || menuErr != nil || window <= 0 || menu != 2 {
					t.Fatalf("%s opening %d invalid chest screen %x", peer.Username(), sequence, open.Data)
				}
				if window != want {
					t.Errorf("%s opening %d window %d, want %d", peer.Username(), sequence, window, want)
				}
				content := wait(server.IDPlayContainerContent)
				if id, err := protocol.NewPacketReader(content.Data).VarInt(); err != nil || id != window {
					t.Fatalf("%s opening %d content window %d, want %d: %v", peer.Username(), sequence, id, window, err)
				}
				var close protocol.Buffer
				close.VarInt(window)
				sendChatWirePacket(t, peer, server.IDPlayCloseContainerSB, close.Bytes())
			}
			openAndClose(actor, 1, 1)
			openAndClose(observer, 1, 1)
			for opening := int32(2); opening <= 102; opening++ {
				openAndClose(actor, opening, (opening-1)%100+1)
			}
			openAndClose(observer, 2, 2)
		})
	}
}
