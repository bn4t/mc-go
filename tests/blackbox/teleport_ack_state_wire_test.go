package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestTeleportAckStateParity(t *testing.T) {
	const stale, pending, repeated = "StaleAck", "PendingAck", "RepeatedAck"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(stale, pending, repeated)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range []struct {
				name  string
				acked bool
			}{{stale, true}, {pending, false}} {
				t.Run(tc.name, func(t *testing.T) {
					sink, pw := useCellSetup(t, target.addr, tc.name, tc.acked, true)
					var packet protocol.Buffer
					packet.VarInt(-1)
					if err := pw.WritePacket(server.IDPlayTeleportConfirmSB, packet.Bytes()); err != nil {
						t.Fatal(err)
					}
					v := runUseCell(t, sink, pw, 8, -61, 0, 1, 61, tc.name)
					checkAcked(t, tc.name, v, 61)
					if v.open != tc.acked || v.tooHigh == tc.acked {
						t.Fatalf("after unrelated acknowledgement: menu open %v, height warning %v, wanted confirmed %v", v.open, v.tooHigh, tc.acked)
					}
				})
			}
			t.Run(repeated, func(t *testing.T) {
				peer := openChatTestPeer(t, target.addr, repeated)
				if err := peer.Command("tp @s 8.5 -60 2.5"); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
				if err != nil {
					t.Fatal(err)
				}
				id, err := protocol.NewPacketReader(p.Data).VarInt()
				if err != nil {
					t.Fatal(err)
				}
				var packet protocol.Buffer
				packet.VarInt(id)
				sendChatWirePacket(t, peer, server.IDPlayTeleportConfirmSB, packet.Bytes())
				disconnect, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayDisconnect })
				if err != nil {
					t.Fatal(err)
				}
				assertChatDisconnect(t, ctx, peer, disconnect, "multiplayer.disconnect.invalid_player_movement")
			})
		})
	}
}
