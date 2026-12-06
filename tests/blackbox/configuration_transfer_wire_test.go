package blackbox

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestConfigurationTransferWireParity(t *testing.T) {
	const name, hostName, port = "ConfigTransfer", "127.0.0.1", 26001
	var host *server.Server
	targets, debugPort := requireNativePacketTargets(t, nil, func(s *server.Server) { host = s })
	defer targets.cleanup()
	want := []byte("\x09127.0.0.1\x91\xcb\x01")
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			conn, reader, writer := loginStart(t, target.addr, name)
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
				invokeNativePacket(t, debugPort, "transfer", hostName, "26001")
			} else {
				if sent, err := host.TransferClient(name, hostName, 65536); err == nil || sent {
					t.Fatalf("invalid port accepted: queued=%t, err=%v", sent, err)
				}
				if sent, err := host.TransferClient(name, hostName, port); err != nil || !sent {
					t.Fatalf("queue Configuration Transfer: queued=%t, err=%v", sent, err)
				}
			}
			p := waitForWirePacket(t, reader, server.IDConfigTransfer)
			if !bytes.Equal(p.Data, want) {
				t.Fatalf("Configuration Transfer body %x, want %x", p.Data, want)
			}
			if target.name == "mc-go" {
				long := strings.Repeat("界", 12000)
				if sent, err := host.TransferClient(name, long, port); err != nil || !sent {
					t.Fatalf("queue multibyte Transfer host: queued=%t, err=%v", sent, err)
				}
				p := waitForWirePacket(t, reader, server.IDConfigTransfer)
				want := append(protocol.AppendVarInt(nil, int32(len(long))), long...)
				want = protocol.AppendVarInt(want, port)
				if !bytes.Equal(p.Data, want) {
					t.Fatalf("multibyte Transfer body is %d bytes, want %d", len(p.Data), len(want))
				}
			}
			sendKnownPacks(t, writer, "26.2")
			receiveFinishConfiguration(t, reader)
			if target.name == "mc-go" {
				if sent, err := host.TransferClient(name, hostName, port); err != nil || sent {
					t.Fatalf("Transfer after Finish: queued=%t, err=%v", sent, err)
				}
			}
			if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
				t.Fatal(err)
			}
			if joined, err := reader.ReadPacket(); err != nil || joined.ID != server.LatestVersion().IDs.PlayJoinGame {
				t.Fatalf("expected Join Game after Finish, got %#x: %v", joined.ID, err)
			}
		})
	}
}
