package blackbox

import (
	"context"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestFlightToggleWireParity(t *testing.T) {
	const name = "FlightWire"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.SetOpLevel(name, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			for _, tc := range []struct {
				flags byte
				state string
			}{{0xff, "1b"}, {0, "0b"}} {
				sendChatWirePacket(t, peer, server.IDPlayPlayerAbilitiesSB, []byte{tc.flags})
				assertFlightStateWithoutEcho(t, peer, tc.state)
			}
		})
	}
}

func assertFlightStateWithoutEcho(t *testing.T, peer *conformance.PlayClient, want string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		if err := peer.Command("data get entity @s abilities.flying"); err != nil {
			t.Fatal(err)
		}
		p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
			return p.ID == server.IDPlayAbilitiesCB || p.ID == server.IDPlayDisconnect ||
				p.ID == server.IDPlaySystemChatCB
		})
		if err != nil {
			t.Fatalf("waiting for flying value %s: %v", want, err)
		}
		if p.ID != server.IDPlaySystemChatCB {
			t.Fatalf("flight toggle yielded packet %#x, body %x", p.ID, p.Data)
		}
		response := chatTextBlackbox(t, p.Data)
		if strings.HasPrefix(response, "commands.data.entity.query") && strings.HasSuffix(response, want) {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("flight value did not reach %s, last response %q", want, response)
		case <-time.After(50 * time.Millisecond):
		}
	}
}
