package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestClientServerLinksWireParity(t *testing.T) {
	const playName, configName = "LinksPlay", "LinksConfig"
	var host *server.Server
	targets, debugPort := requireNativePacketTargets(t, nil, func(s *server.Server) { host = s })
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	want := []byte("\x02\x01\x02\x1chttps://example.invalid/help\x00\x08\x00\x0aDocs\xed\xa0\xbc\xed\xbc\x8e\x1chttps://example.invalid/docs")
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			play := openChatTestPeer(t, target.addr, playName)
			conn, reader, writer := loginStart(t, target.addr, configName)
			defer conn.Close()
			readLoginSuccess(t, reader, writer, target.name)
			if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
				t.Fatal(err)
			}
			scanConfigForKnownPacks(t, target.name, reader)
			if err := conn.SetDeadline(time.Now().Add(28 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if target.name == "vanilla" {
				invokeNativePacket(t, debugPort, "play-links")
			} else {
				links := []server.ClientServerLink{
					{Type: server.ServerLinkSupport, URL: "https://example.invalid/help"},
					{Type: server.ServerLinkCustom, Label: "Docs🌎", URL: "https://example.invalid/docs"},
				}
				for _, name := range []string{playName, configName} {
					if sent, err := host.SetClientServerLinks(name, links); err != nil || !sent {
						t.Fatalf("queue Server Links for %s: queued=%t, err=%v", name, sent, err)
					}
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			p, err := play.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == ids.PlayServerLinks })
			if err != nil || !bytes.Equal(p.Data, want) {
				t.Fatalf("Play Server Links body %x, want %x: %v", p.Data, want, err)
			}
			cfg := waitForWirePacket(t, reader, ids.ConfigServerLinks)
			if !bytes.Equal(cfg.Data, want) {
				t.Fatalf("Configuration Server Links body %x, want %x", cfg.Data, want)
			}
			if target.name == "mc-go" {
				for _, invalid := range []server.ClientServerLink{
					{Type: 10, URL: "https://example.invalid"},
					{Type: server.ServerLinkBugReport, URL: "file:///example"},
					{Type: server.ServerLinkCustom, Label: 0, URL: "https://example.invalid"},
				} {
					if sent, err := host.SetClientServerLinks(configName, []server.ClientServerLink{invalid}); err == nil || sent {
						t.Fatalf("invalid link accepted: queued=%t, err=%v", sent, err)
					}
				}
				if sent, err := host.SetClientServerLinks(configName, nil); err != nil || !sent {
					t.Fatalf("clear Server Links: queued=%t, err=%v", sent, err)
				}
				if cleared := waitForWirePacket(t, reader, ids.ConfigServerLinks); !bytes.Equal(cleared.Data, []byte{0}) {
					t.Fatalf("clear Server Links body %x", cleared.Data)
				}
			}
			sendKnownPacks(t, writer, "26.2")
			receiveFinishConfiguration(t, reader)
			if target.name == "mc-go" {
				if sent, err := host.SetClientServerLinks(configName, nil); err != nil || sent {
					t.Fatalf("Server Links after Finish: queued=%t, err=%v", sent, err)
				}
			}
			if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
				t.Fatal(err)
			}
			if joined, err := reader.ReadPacket(); err != nil || joined.ID != ids.PlayJoinGame {
				t.Fatalf("expected Join Game after Finish, got %#x: %v", joined.ID, err)
			}
		})
	}
}
