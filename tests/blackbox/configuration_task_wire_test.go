package blackbox

import (
	"testing"
	"time"

	"mc-go/internal/server"
)

func TestConfigurationTaskRejectionParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, scenario := range []struct {
				name string
				id   int32
				body []byte
			}{
				{"malformed finish before registry sync", server.IDConfigFinishAck, []byte{0}},
				{"unsolicited conduct acceptance", server.IDConfigAcceptCodeOfConduct, nil},
			} {
				t.Run(scenario.name, func(t *testing.T) {
					conn, reader, writer := loginStart(t, target.addr, "ConfigTaskProbe")
					defer conn.Close()
					readLoginSuccess(t, reader, writer, target.name)
					if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
						t.Fatal(err)
					}
					scanConfigForKnownPacks(t, target.name, reader)
					if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
						t.Fatal(err)
					}
					if err := writer.WritePacket(scenario.id, scenario.body); err != nil {
						t.Fatal(err)
					}
					reply := waitForWirePacket(t, reader, server.IDConfigDisconnect)
					assertWireDisconnect(t, reader, reply.Data, false, "disconnect.genericReason")
				})
			}
		})
	}
}
