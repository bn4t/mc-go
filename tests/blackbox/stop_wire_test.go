package blackbox

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestStopReplyWireParity(t *testing.T) {
	const name = "StopProbe"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			assertPlayControlOutcome(t, peer, "")
			if err := peer.Command("stop"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == server.IDPlayDisconnect ||
					(p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "commands.stop.stopping")
			})
			if err != nil || p.ID != server.IDPlaySystemChatCB {
				t.Fatalf("stop reply = packet %#x, body %x, error %v", p.ID, p.Data, err)
			}
			p, err = peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayDisconnect })
			const reason = "\x0a\x08\x00\x09translate\x00\x26multiplayer.disconnect.server_shutdown\x00"
			if err != nil || string(p.Data) != reason {
				t.Fatalf("stop disconnect = %x, error %v, want %x", p.Data, err, reason)
			}
			if _, err := peer.ReadPacket(ctx); !errors.Is(err, io.EOF) {
				t.Fatalf("stream after stop disconnect = %v, want EOF", err)
			}
		})
	}
}
