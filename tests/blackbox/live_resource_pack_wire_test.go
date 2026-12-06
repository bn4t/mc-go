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

func TestClientResourcePackLifecycleWireParity(t *testing.T) {
	const playName, configName = "NativePackPlay", "NativePackCfg"
	pack := server.ClientResourcePack{
		ID:  [16]byte{1, 35, 69, 103, 137, 171, 205, 239, 129, 35, 69, 103, 137, 171, 205, 239},
		URL: "https://example.invalid/pack.zip",
	}
	var host *server.Server
	targets, debugPort := requireNativePacketTargets(t, nil, func(s *server.Server) { host = s })
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	want := append(append([]byte(nil), pack.ID[:]...), []byte("\x20https://example.invalid/pack.zip\x00\x00\x00")...)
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
				invokeNativePacket(t, debugPort, "pack-lifecycle")
			} else {
				for _, name := range []string{playName, configName} {
					if sent, err := host.PushClientResourcePack(name, pack); err != nil || !sent {
						t.Fatalf("push pack for %s: queued=%t, err=%v", name, sent, err)
					}
				}
				host.PopResourcePack(nil)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			for _, step := range []struct {
				configID, playID int32
				body             []byte
			}{{ids.ConfigResourcePackPush, ids.PlayResourcePackPush, want}, {ids.ConfigResourcePackPop, ids.PlayResourcePackPop, []byte{0}}} {
				cfg := waitForWirePacket(t, reader, step.configID)
				if !bytes.Equal(cfg.Data, step.body) {
					t.Fatalf("Configuration %#x body %x, want %x", step.configID, cfg.Data, step.body)
				}
				p, err := play.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == step.playID })
				if err != nil || !bytes.Equal(p.Data, step.body) {
					t.Fatalf("Play %#x body %x, want %x: %v", step.playID, p.Data, step.body, err)
				}
			}
			for action := range int32(8) {
				var reply protocol.Buffer
				reply.UUID(pack.ID)
				reply.VarInt(action)
				if err := play.SendPacket(server.IDPlayResourcePackSB, reply.Bytes()); err != nil {
					t.Fatal(err)
				}
			}
			capturePlayCommand(t, play, "list")
			sendKnownPacks(t, writer, "26.2")
			receiveFinishConfiguration(t, reader)
			if target.name == "mc-go" {
				if sent, err := host.PushClientResourcePack(configName, pack); err != nil || sent {
					t.Fatalf("resource pack after Finish: queued=%t, err=%v", sent, err)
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
