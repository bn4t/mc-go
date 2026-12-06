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

func TestInventoryMapMarkerWireParity(t *testing.T) {
	const name = "MapMarkerWire"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	id := server.LatestVersion().IDs.PlayMapItemData
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "tp @s 0.5 -60 0.5 0 0", server.IDPlaySyncPos)
			if err := peer.Move(.5, -60, .5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			capturePlayCommand(t, peer, "item replace entity @s hotbar.0 with minecraft:map")
			var use protocol.Buffer
			use.VarInt(0)
			use.VarInt(1)
			use.Float(0)
			use.Float(0)
			sendChatWirePacket(t, peer, server.IDPlayUseItemSB, use.Bytes())
			nextMap := func() []byte {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id })
				if err != nil {
					t.Fatalf("waiting for map update: %v", err)
				}
				return p.Data
			}
			initial := []byte{0, 0, 0, 1, 1, 0, 1, 1, 0, 0, 128, 128, 0, 0, 0x80, 0x80, 1}
			if got := nextMap(); len(got) != len(initial)+128*128 || !bytes.HasPrefix(got, initial) {
				t.Fatalf("initial map header %x and length %d", got[:min(len(got), len(initial))], len(got))
			}
			for _, step := range []struct {
				command string
				body    []byte
			}{
				{"tp @s 2.5 -60 -1.5 90 0", []byte{0, 0, 0, 1, 1, 0, 5, 254, 4, 0, 0}},
				{"tp @s 70.5 -60 0.5 0 0", []byte{0, 0, 0, 1, 1, 6, 127, 1, 0, 0, 0}},
				{"tp @s 325.5 -60 0.5 0 0", []byte{0, 0, 0, 1, 0, 0}},
				{"tp @s 0.5 -60 0.5 0 0", []byte{0, 0, 0, 1, 1, 0, 1, 1, 0, 0, 0}},
			} {
				if err := peer.Command(step.command); err != nil {
					t.Fatal(err)
				}
				if got := nextMap(); !bytes.Equal(got, step.body) {
					t.Fatalf("%q map update %x, want %x", step.command, got[:min(len(got), 24)], step.body)
				}
			}
		})
	}
}
