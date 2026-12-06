package blackbox

import (
	"bytes"
	"context"
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestClientPingWireParity(t *testing.T) {
	const playName, configName = "PingPlay", "PingConfig"
	const token int32 = -2119438318
	var host *server.Server
	targets, debugPort := requireNativePacketTargets(t, nil, func(s *server.Server) { host = s })
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	var want protocol.Buffer
	want.Int(token)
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
				invokeNativePacket(t, debugPort, "ping", strconv.FormatInt(int64(token), 10))
			} else if !host.SendClientPing(playName, token) || !host.SendClientPing(configName, token) {
				t.Fatal("host did not queue Ping in both phases")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			p, err := play.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == ids.PlayPing })
			cancel()
			if err != nil || !bytes.Equal(p.Data, want.Bytes()) {
				t.Fatalf("Play Ping body %x, want %x: %v", p.Data, want.Bytes(), err)
			}
			if err := play.SendPacket(server.IDPlayPongSB, p.Data); err != nil {
				t.Fatal(err)
			}
			capturePlayCommand(t, play, "list")
			cfg := waitForWirePacket(t, reader, ids.ConfigPing)
			if !bytes.Equal(cfg.Data, want.Bytes()) {
				t.Fatalf("Configuration Ping body %x, want %x", cfg.Data, want.Bytes())
			}
			if err := writer.WritePacket(server.IDConfigPongSB, cfg.Data); err != nil {
				t.Fatal(err)
			}
			sendKnownPacks(t, writer, "26.2")
			receiveFinishConfiguration(t, reader)
			if target.name == "mc-go" && host.SendClientPing(configName, token) {
				t.Fatal("queued Ping after Finish Configuration")
			}
			if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
				t.Fatal(err)
			}
			joined, err := reader.ReadPacket()
			if err != nil || joined.ID != ids.PlayJoinGame {
				t.Fatalf("expected Join Game after Finish, got %#x: %v", joined.ID, err)
			}
		})
	}
}
