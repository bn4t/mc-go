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

func TestInitialMapDataWireParity(t *testing.T) {
	const name = "InitialMapWire"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	packetID := server.LatestVersion().IDs.PlayMapItemData
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			for i, tc := range []struct {
				command string
				x, z    float64
				yaw     float32
				marker  [3]byte
			}{
				{"tp @s 0.5 -60 0.5 0 0", 0.5, 0.5, 0, [3]byte{1, 1, 0}},
				{"tp @s -129.5 -60 130.5 90 0", -129.5, 130.5, 90, [3]byte{254, 5, 4}},
			} {
				capturePlayCommand(t, peer, tc.command, server.IDPlaySyncPos)
				if err := peer.Move(tc.x, -60, tc.z, tc.yaw, 0, true); err != nil {
					t.Fatal(err)
				}
				capturePlayCommand(t, peer, "item replace entity @s hotbar.0 with minecraft:map")
				var use protocol.Buffer
				use.VarInt(0)
				use.VarInt(int32(i + 1))
				use.Float(tc.yaw)
				use.Float(0)
				sendChatWirePacket(t, peer, server.IDPlayUseItemSB, use.Bytes())

				ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
				packet, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == packetID })
				cancel()
				if err != nil {
					t.Fatalf("map %d initial packet: %v", i, err)
				}
				// ID, scale, locked, present decorations, one player marker,
				// unnamed decoration, then a full blank 128-by-128 patch.
				want := append([]byte{byte(i), 0, 0, 1, 1, 0}, tc.marker[:]...)
				want = append(want, 0, 128, 128, 0, 0, 0x80, 0x80, 0x01)
				want = append(want, make([]byte, 128*128)...)
				if !bytes.Equal(packet.Data, want) {
					t.Fatalf("map %d body length %d and header %x, want length %d and header %x", i,
						len(packet.Data), packet.Data[:min(17, len(packet.Data))], len(want), want[:17])
				}
				capturePlayCommand(t, peer, "clear @s minecraft:filled_map")
			}
		})
	}
}
