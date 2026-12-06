package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/internal/server"
)

func TestClientChatAndPayloadWireParity(t *testing.T) {
	const playName, configName = "NativeChats", "NativeReset"
	var host *server.Server
	targets, debugPort := requireNativePacketTargets(t, nil, func(s *server.Server) { host = s })
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	var signature [256]byte
	for i := range signature {
		signature[i] = byte(i)
	}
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
				invokeNativePacket(t, debugPort, "chat-and-payload")
			} else {
				if !host.ResetConfigurationChat(configName) {
					t.Fatal("could not queue Reset Chat")
				}
				if sent, err := host.SendClientCustomPayload(configName, "example:config", []byte{0, 0xff}); err != nil || !sent {
					t.Fatalf("queue configuration payload: queued=%t, err=%v", sent, err)
				}
				if sent, err := host.SendClientCustomPayload(playName, "minecraft:brand", []byte("\x07interop")); err != nil || !sent {
					t.Fatalf("queue brand payload: queued=%t, err=%v", sent, err)
				}
				if sent, err := host.SendClientCustomPayload(playName, "example:opaque", nil); err != nil || !sent {
					t.Fatalf("queue opaque payload: queued=%t, err=%v", sent, err)
				}
				if !host.DeleteClientChat(playName, signature) {
					t.Fatal("could not queue Delete Chat")
				}
			}
			if p := waitForWirePacket(t, reader, ids.ConfigResetChat); len(p.Data) != 0 {
				t.Fatalf("Reset Chat body %x", p.Data)
			}
			if target.name == "mc-go" {
				want := []byte("\x0eexample:config\x00\xff")
				if p := waitForWirePacket(t, reader, ids.ConfigPluginMessageCB); !bytes.Equal(p.Data, want) {
					t.Fatalf("configuration payload %x, want %x", p.Data, want)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			assertPlay := func(id int32, want []byte) {
				t.Helper()
				p := waitReconfigurationPacket(t, ctx, play, id)
				if !bytes.Equal(p.Data, want) {
					t.Fatalf("packet %#x body %x, want %x", id, p.Data[:min(32, len(p.Data))], want[:min(32, len(want))])
				}
			}
			assertPlay(ids.PlayCustomPayloadCB, []byte("\x0fminecraft:brand\x07interop"))
			assertPlay(ids.PlayCustomPayloadCB, []byte("\x0eexample:opaque"))
			assertPlay(ids.PlayDeleteChat, append([]byte{0}, signature[:]...))
			if target.name == "vanilla" {
				assertPlay(ids.PlayDeleteChat, []byte{4})
			} else {
				payload := bytes.Repeat([]byte{0, 0x80, 0xff}, 12000)
				if sent, err := host.SendClientCustomPayload(playName, "example:opaque", payload); err != nil || !sent {
					t.Fatalf("queue binary payload: queued=%t, err=%v", sent, err)
				}
				assertPlay(ids.PlayCustomPayloadCB, append([]byte("\x0eexample:opaque"), payload...))
			}
			sendKnownPacks(t, writer, "26.2")
			receiveFinishConfiguration(t, reader)
			if target.name == "mc-go" && host.ResetConfigurationChat(configName) {
				t.Fatal("queued Reset Chat after Finish Configuration")
			}
			if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
				t.Fatal(err)
			}
			if joined, err := reader.ReadPacket(); err != nil || joined.ID != ids.PlayJoinGame {
				t.Fatalf("expected Join Game after Finish, got %#x: %v", joined.ID, err)
			}
			if target.name != "mc-go" {
				return
			}
			if !host.ReconfigurePlayerWithChatReset(playName) {
				t.Fatal("could not start reconfiguration with chat reset")
			}
			waitReconfigurationPacket(t, ctx, play, server.IDPlayStartConfiguration)
			if err := play.SendPacket(server.IDPlayConfigurationAcknowledgedSB, nil); err != nil {
				t.Fatal(err)
			}
			for _, id := range []int32{ids.ConfigResetChat, ids.ConfigFinish} {
				p, err := play.ReadPacket(ctx)
				if err != nil || p.ID != id || len(p.Data) != 0 {
					t.Fatalf("reconfiguration packet is %#x (%x), want empty %#x: %v", p.ID, p.Data, id, err)
				}
			}
			if err := play.SendPacket(server.IDConfigFinishAck, nil); err != nil {
				t.Fatal(err)
			}
			waitReconfigurationPacket(t, ctx, play, ids.PlayJoinGame)
		})
	}
}
