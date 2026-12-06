package blackbox

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestClientReportDetailsWireParity(t *testing.T) {
	const playName, configName = "ReportPlay", "ReportConfig"
	var host *server.Server
	targets, debugPort := requireNativePacketTargets(t, nil, func(s *server.Server) { host = s })
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	want := []byte("\x02\x06Region\x05north\x05Shard\x06é🌎")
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
				invokeNativePacket(t, debugPort, "report-details")
			} else {
				for _, name := range []string{playName, configName} {
					if sent, err := host.SendClientReportDetails(name, map[string]string{"Shard": "é🌎", "Region": "north"}); err != nil || !sent {
						t.Fatalf("queue Report Details for %s: queued=%t, err=%v", name, sent, err)
					}
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			p, err := play.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == ids.PlayCustomReportDetails })
			if err != nil || !bytes.Equal(p.Data, want) {
				t.Fatalf("Play Report Details body %x, want %x: %v", p.Data, want, err)
			}
			cfg := waitForWirePacket(t, reader, ids.ConfigReportDetails)
			if !bytes.Equal(cfg.Data, want) {
				t.Fatalf("Configuration Report Details body %x, want %x", cfg.Data, want)
			}
			if target.name == "mc-go" {
				tooMany := make(map[string]string)
				for i := range 33 {
					tooMany[strconv.Itoa(i)] = ""
				}
				for _, invalid := range []map[string]string{
					tooMany,
					{strings.Repeat("🌎", 65): "x"},
					{"Region": strings.Repeat("x", 4097)},
					{"Region": "\xff"},
				} {
					if sent, err := host.SendClientReportDetails(configName, invalid); err == nil || sent {
						t.Fatalf("invalid report details were accepted: queued=%t, err=%v", sent, err)
					}
				}
				if sent, err := host.SendClientReportDetails(configName, nil); err != nil || !sent {
					t.Fatalf("clear report details: queued=%t, err=%v", sent, err)
				}
				if cfg := waitForWirePacket(t, reader, ids.ConfigReportDetails); !bytes.Equal(cfg.Data, []byte{0}) {
					t.Fatalf("clear report details body %x", cfg.Data)
				}
			}
			sendKnownPacks(t, writer, "26.2")
			receiveFinishConfiguration(t, reader)
			if target.name == "mc-go" {
				if sent, err := host.SendClientReportDetails(configName, nil); err != nil || sent {
					t.Fatalf("report details after Finish: queued=%t, err=%v", sent, err)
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
