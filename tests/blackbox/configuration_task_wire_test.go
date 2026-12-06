package blackbox

import (
	"errors"
	"io"
	"syscall"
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
				name        string
				id          int32
				body        []byte
				afterFinish bool
			}{
				{"malformed finish before registry sync", server.IDConfigFinishAck, []byte{0}, false},
				{"unsolicited conduct acceptance", server.IDConfigAcceptCodeOfConduct, nil, false},
				{"late conduct acceptance", server.IDConfigAcceptCodeOfConduct, nil, true},
				{"late known packs", server.IDConfigKnownPacks, []byte{0}, true},
				{"late malformed known packs", server.IDConfigKnownPacks, []byte{1}, true},
				{"late malformed finish", server.IDConfigFinishAck, []byte{0}, true},
			} {
				t.Run(scenario.name, func(t *testing.T) {
					conn, reader, writer := loginStart(t, target.addr, "ConfigTaskProbe")
					defer conn.Close()
					readLoginSuccess(t, reader, writer, target.name)
					if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
						t.Fatal(err)
					}
					scanConfigForKnownPacks(t, target.name, reader)
					if scenario.afterFinish {
						sendKnownPacks(t, writer, "26.2")
						receiveFinishConfiguration(t, reader)
					}
					if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
						t.Fatal(err)
					}
					if err := writer.WritePacket(scenario.id, scenario.body); err != nil {
						t.Fatal(err)
					}
					if scenario.afterFinish {
						reply, err := reader.ReadPacket()
						if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
							t.Fatalf("expected connection close, got packet %#x (%x), %v", reply.ID, reply.Data, err)
						}
						return
					}
					reply := waitForWirePacket(t, reader, server.IDConfigDisconnect)
					assertWireDisconnect(t, reader, reply.Data, false, "disconnect.genericReason")
				})
			}
		})
	}
}
