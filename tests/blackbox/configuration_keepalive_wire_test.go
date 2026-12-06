package blackbox

import (
	"errors"
	"io"
	"strconv"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestFinishConfigurationKeepAliveParity(t *testing.T) {
	targets := requireBlackbox(t)
	t.Cleanup(targets.cleanup)

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		for index, scenario := range []string{"matching", "replayed", "unsolicited", "malformed"} {
			t.Run(target.name+"/"+scenario, func(t *testing.T) {
				t.Parallel()
				conn, reader, writer := loginStart(t, target.addr, "FinishEcho"+strconv.Itoa(index))
				defer conn.Close()
				readLoginSuccess(t, reader, writer, target.name)
				if err := conn.SetDeadline(time.Now().Add(40 * time.Second)); err != nil {
					t.Fatal(err)
				}
				if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
					t.Fatal(err)
				}
				scanConfigForKnownPacks(t, target.name, reader)
				var reply []byte
				switch scenario {
				case "matching", "replayed":
					packet := waitForWirePacket(t, reader, server.IDConfigKeepAliveCB)
					if len(packet.Data) != 8 {
						t.Fatalf("want eight-byte Configuration challenge, got %x", packet.Data)
					}
					reply = packet.Data
				case "unsolicited":
					var body protocol.Buffer
					body.Long(-7)
					reply = body.Bytes()
				}
				sendKnownPacks(t, writer, "26.2")
				receiveFinishConfiguration(t, reader)
				if err := writer.WritePacket(server.IDConfigKeepAliveSB, reply); err != nil {
					t.Fatal(err)
				}
				if scenario == "matching" {
					if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
						t.Fatal(err)
					}
					waitForWirePacket(t, reader, server.IDPlayJoinGame)
					return
				}
				if scenario == "replayed" {
					if err := writer.WritePacket(server.IDConfigKeepAliveSB, reply); err != nil {
						t.Fatal(err)
					}
				}
				packet, err := reader.ReadPacket()
				if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
					t.Fatalf("want connection close after Finish, got packet %#x, %v", packet.ID, err)
				}
			})
		}
	}
}
