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

func TestPlayTransferWireParity(t *testing.T) {
	const player = "TransferWire"
	const host = "127.0.0.1"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(player)}, func(s *server.Server) {
		s.SetOpLevel(player, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, player)
			for _, step := range []struct {
				command string
				port    int32
			}{{"transfer " + host, 25565}, {"transfer " + host + " 26001 @s", 26001}} {
				if err := peer.Command(step.command); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
				id := server.LatestVersion().IDs.PlayTransfer
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == id || p.ID == server.IDPlayDisconnect
				})
				cancel()
				var want protocol.Buffer
				want.String(host)
				want.VarInt(step.port)
				if err != nil || p.ID != id || !bytes.Equal(p.Data, want.Bytes()) {
					t.Fatalf("%q yielded packet %#x, body %x, error %v, want transfer body %x", step.command, p.ID, p.Data, err, want.Bytes())
				}
			}
			assertPlayControlOutcome(t, peer, "")
		})
	}
}
