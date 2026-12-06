package blackbox

import (
	"bytes"
	"context"
	"encoding/hex"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestMapPatchWireParity(t *testing.T) {
	const player = "MapPatchWire"
	var host *server.Server
	targets, port := requireNativePacketTargets(t, nil, func(s *server.Server) { host = s })
	defer targets.cleanup()
	id := server.LatestVersion().IDs.PlayMapItemData
	rect := &server.ClientMapPatch{StartX: 126, StartY: 2, Width: 2, Height: 2, Colors: []byte{0, 0x29, 0x80, 0xff}}
	samples := []struct {
		decorations []server.ClientMapDecoration
		patch       *server.ClientMapPatch
		wire        string
	}{
		{nil, rect, "ac0203010002027e0204002980ff"},
		{[]server.ClientMapDecoration{}, nil, "ac020301010000"},
		{[]server.ClientMapDecoration{
			{Type: "red_marker", X: -128, Y: 127, Rotation: 7, Label: "Harbor 🌎"},
			{Type: "minecraft:player_off_map", X: -1},
		}, rect, "ac020301010202807f070108000d486172626f7220eda0bcedbc8e06ff00000002027e0204002980ff"},
	}
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, player)
			if target.name == "vanilla" {
				invokeNativePacket(t, port, "map-patches")
			} else {
				for _, invalid := range []server.ClientMapUpdate{
					{ID: 300, Patch: &server.ClientMapPatch{StartX: 127, Width: 2, Height: 1, Colors: []byte{0, 0}}},
					{ID: 300, Patch: &server.ClientMapPatch{Width: 1, Height: 2, Colors: []byte{0}}},
					{ID: 300, Decorations: []server.ClientMapDecoration{{Type: "example:unknown"}}},
				} {
					if sent, err := host.SendClientMapUpdate(player, invalid); err == nil || sent {
						t.Fatalf("invalid map packet queued=%v error=%v for %+v", sent, err, invalid)
					}
				}
			}
			for i, sample := range samples {
				if target.name == "mc-go" {
					update := server.ClientMapUpdate{ID: 300, Scale: 3, Locked: true,
						Decorations: sample.decorations, Patch: sample.patch}
					if sent, err := host.SendClientMapUpdate(player, update); err != nil || !sent {
						t.Fatalf("map %d queued=%v error=%v", i, sent, err)
					}
				}
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				packet, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id })
				cancel()
				want, hexErr := hex.DecodeString(sample.wire)
				if hexErr != nil {
					t.Fatal(hexErr)
				}
				if err != nil || !bytes.Equal(packet.Data, want) {
					t.Fatalf("map %d body %x, want %x: %v", i, packet.Data, want, err)
				}
			}
		})
	}
}
