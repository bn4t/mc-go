//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/internal/server"
)

// Vanilla decodes a body before it queues the packet. A malformed one ends the
// connection at once. Neither the requests that still wait for their tick nor
// a later command is answered.
func TestPlayPacketMalformedBeforeTickParity(t *testing.T) {
	const admin = "MalformedAdmin"
	trials := []struct {
		player string
		id     int32
		body   []byte
	}{
		{"MalformedShort", server.IDPlaySwingArmSB, nil},
		{"MalformedEnum", server.IDPlayPlayerActionSB, append([]byte{8}, make([]byte, 10)...)},
		{"MalformedTail", server.IDPlayMoveStatusSB, []byte{1, 0}},
		{"MalformedTag", server.IDPlayEntityTagQuerySB, []byte{1, 1, 0}},
		{"MalformedText", server.IDPlayRenameItemSB, []byte{5, 'a'}},
	}
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(admin)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(admin, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			host := openChatTestPeer(t, target.addr, admin)
			for _, trial := range trials {
				peer := openChatTestPeer(t, target.addr, trial.player)
				capturePlayCommand(t, host, "tick rate 1")
				// The next tick is a full second after the second receipt.
				awaitPacketTick(t, peer)
				awaitPacketTick(t, peer)
				start := time.Now()
				if err := peer.SendPacket(server.IDPlayCommandSuggestionSB, suggestionRequest(1)); err != nil {
					t.Fatal(err)
				}
				if err := peer.SendPacket(trial.id, trial.body); err != nil {
					t.Fatal(err)
				}
				_ = peer.Command("help") // the peer may already be gone
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				var after time.Duration
				for {
					p, err := peer.ReadPacket(ctx)
					if err != nil {
						if after == 0 || !loginBodyPeerClosed(err) {
							t.Errorf("%s: read ended with %v, disconnect after %v", trial.player, err, after)
						}
						break
					}
					switch p.ID {
					case server.IDPlayCommandSuggestionsCB, server.IDPlaySystemChatCB:
						t.Errorf("%s: %#x answered at %v", trial.player, p.ID, time.Since(start))
					case server.IDPlayDisconnect:
						after = time.Since(start)
						if !bytes.Contains(p.Data, []byte("DecoderException")) {
							t.Errorf("%s: disconnect %q", trial.player, p.Data)
						}
					}
				}
				cancel()
				t.Logf("%s: disconnect after %v", trial.player, after)
				if after > 600*time.Millisecond {
					t.Errorf("%s: disconnect waited %v", trial.player, after)
				}
				capturePlayCommand(t, host, "tick rate 20")
			}
		})
	}
}
