package blackbox

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestClientChatUIWireParity(t *testing.T) {
	const name = "ChatUI"
	var host *server.Server
	targets, debugPort := requireNativePacketTargets(t, nil, func(s *server.Server) { host = s })
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	wantTab := []byte("\x08\x00\x06Server\x08\x00\x0dStatus \xed\xa0\xbc\xed\xbc\x8e")
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			if target.name == "vanilla" {
				invokeNativePacket(t, debugPort, "play-chat-ui")
			} else {
				if sent, err := host.SetClientTabList(name, "Server", "Status 🌎"); err != nil || !sent {
					t.Fatalf("queue tab-list header and footer: queued=%t, err=%v", sent, err)
				}
				entries := []string{"alpha", "β"}
				for _, action := range []server.ChatCompletionAction{server.ChatCompletionsAdd, server.ChatCompletionsRemove, server.ChatCompletionsSet} {
					if sent, err := host.UpdateClientChatCompletions(name, action, entries); err != nil || !sent {
						t.Fatalf("queue chat completion action %d: queued=%t, err=%v", action, sent, err)
					}
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			assertPacket := func(id int32, want []byte) {
				t.Helper()
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id })
				if err != nil || !bytes.Equal(p.Data, want) {
					t.Fatalf("packet %#x body %x, want %x: %v", id, p.Data, want, err)
				}
			}
			assertPacket(ids.PlayTabList, wantTab)
			for mode := range 3 {
				want := append([]byte{byte(mode)}, []byte("\x02\x05alpha\x02β")...)
				assertPacket(ids.PlayCustomChatCompletions, want)
			}
			if target.name == "mc-go" {
				if sent, err := host.SetClientTabList(name, "", ""); err != nil || !sent {
					t.Fatalf("clear tab-list header and footer: queued=%t, err=%v", sent, err)
				}
				if sent, err := host.UpdateClientChatCompletions(name, server.ChatCompletionsSet, nil); err != nil || !sent {
					t.Fatalf("clear chat completions: queued=%t, err=%v", sent, err)
				}
				assertPacket(ids.PlayTabList, []byte{8, 0, 0, 8, 0, 0})
				assertPacket(ids.PlayCustomChatCompletions, []byte{2, 0})

				long := strings.Repeat("界", 12000)
				if sent, err := host.UpdateClientChatCompletions(name, server.ChatCompletionsSet, []string{long}); err != nil || !sent {
					t.Fatalf("queue multibyte completion: queued=%t, err=%v", sent, err)
				}
				want := append([]byte{2, 1}, protocol.AppendVarInt(nil, int32(len(long)))...)
				assertPacket(ids.PlayCustomChatCompletions, append(want, long...))
			}
			capturePlayCommand(t, peer, "list")
		})
	}
}
