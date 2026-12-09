package blackbox

import (
	"testing"
	"time"

	"mc-go/internal/server"
)

func TestEarlyConfigurationFinishFramingParity(t *testing.T) {
	props := map[string]string{"enable-code-of-conduct": "true", "resource-pack": resourcePackProbeURL}
	files := map[string]string{"codeofconduct/en_us.txt": "Read the rules.\n"}
	setup := blackboxPropertiesWithFiles(t, "enable-code-of-conduct=true\nresource-pack="+resourcePackProbeURL+"\n", files)
	targets := requireBlackboxFiles(t, props, files, setup)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		for _, phase := range []string{"known_packs", "conduct", "resource_pack"} {
			t.Run(target.name+"/"+phase, func(t *testing.T) {
				conn, reader, writer := loginStart(t, target.addr, "EarlyFinish")
				defer conn.Close()
				if err := conn.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
					t.Fatal(err)
				}
				send := func(id int32, body []byte) {
					t.Helper()
					if err := writer.WritePacket(id, body); err != nil {
						t.Fatal(err)
					}
				}
				readLoginSuccess(t, reader, writer, target.name)
				send(server.IDLoginAcknowledged, nil)
				send(server.IDConfigClientInformation, localizedClientInformationBody("en_us", 2))
				scanConfigForKnownPacks(t, target.name, reader)
				if phase != "known_packs" {
					sendKnownPacks(t, writer, "26.2")
					waitForWirePacket(t, reader, configConductID)
				}
				if phase == "resource_pack" {
					send(configAcceptConductID, nil)
					waitForWirePacket(t, reader, packPushID)
				}
				body := []byte{0, 0}
				send(server.IDConfigFinishAck, body)
				p, err := reader.ReadPacket()
				if err != nil || p.ID != server.IDConfigDisconnect {
					t.Fatalf("got packet %#x, %v, want Configuration Disconnect", p.ID, err)
				}
				reason := assertWireDisconnect(t, reader, p.Data, false, "disconnect.genericReason")
				assertCommonPacketDecodeDetail(t, reason, "configuration", "finish_configuration", "ServerboundFinishConfigurationPacket", len(body))
			})
		}
	}
}
