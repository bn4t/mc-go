package blackbox

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestConfigurationServerLinksParity(t *testing.T) {
	for _, scenario := range []struct {
		name, link string
		advertised bool
	}{
		{
			name:       "configured HTTPS link",
			link:       "HTTPS://example.invalid/report?component=wire%2Fjoin#status",
			advertised: true,
		},
		{
			name: "unsupported URI scheme",
			link: "ftp://example.invalid/report",
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			targets := requireBlackboxCfg(t, map[string]string{"bug-report-link": scenario.link}, func(s *server.Server) {
				applyHandshakeFixtureProperties(t, s, "bug-report-link="+scenario.link)
			})
			defer targets.cleanup()
			for _, target := range []struct{ name, address string }{
				{"vanilla", targets.vanilla},
				{"mc-go", targets.mcgo},
			} {
				t.Run(target.name, func(t *testing.T) {
					conn, reader, writer := loginStart(t, target.address, "ServerLinkWire")
					defer conn.Close()
					readLoginSuccess(t, reader, writer, target.address)
					if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
						t.Fatal(err)
					}
					packet, err := reader.ReadPacket()
					if err != nil || packet.ID != server.IDConfigPluginMessageCB {
						t.Fatalf("want brand first, got %#x, %v", packet.ID, err)
					}
					packet, err = reader.ReadPacket()
					if err != nil {
						t.Fatal(err)
					}
					if scenario.advertised {
						if packet.ID != server.IDConfigServerLinks {
							t.Fatalf("want Server Links after brand, got %#x", packet.ID)
						}
						body := protocol.NewPacketReader(packet.Data)
						count, err := body.VarInt()
						if err != nil || count != 1 {
							t.Fatalf("want one server link, got %d, %v", count, err)
						}
						known, err := body.Bool()
						if err != nil || !known {
							t.Fatalf("want built-in link type, got %v, %v", known, err)
						}
						linkType, err := body.VarInt()
						if err != nil || linkType != 0 {
							t.Fatalf("want bug-report link type, got %d, %v", linkType, err)
						}
						link, err := body.String()
						if err != nil || link != scenario.link || body.Remaining() != 0 {
							t.Fatalf("unexpected link %q, %d trailing bytes, %v", link, body.Remaining(), err)
						}
						packet, err = reader.ReadPacket()
					}
					if err != nil || packet.ID != server.IDConfigFeatureFlags {
						t.Fatalf("want feature flags after optional links, got %#x, %v", packet.ID, err)
					}
					scanConfigForKnownPacks(t, target.name, reader)
					sendKnownPacks(t, writer, "99.9-test")
					receiveFinishConfiguration(t, reader)
					if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
						t.Fatal(err)
					}
					drainToJoinBlackbox(t, target.name, reader)
				})
			}
		})
	}
}
