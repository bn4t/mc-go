package blackbox

import (
	"testing"
	"time"

	"mc-go/internal/server"
)

func TestPlayMarkerFramingParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		for _, tc := range []struct {
			name string
			id   int32
			body []byte
		}{
			{"player loaded empty", server.IDPlayPlayerLoadedSB, nil},
			{"player loaded with trailing byte", server.IDPlayPlayerLoadedSB, []byte{0}},
			{"client tick end empty", server.IDPlayClientTickEndSB, nil},
			{"client tick end with trailing byte", server.IDPlayClientTickEndSB, []byte{0}},
		} {
			t.Run(target.name+"/"+tc.name, func(t *testing.T) {
				conn, reader, writer := joinPlayBlackboxView(t, target.addr, "MarkerProbe", 2)
				defer conn.Close()
				if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
					t.Fatal(err)
				}
				if err := writer.WritePacket(tc.id, tc.body); err != nil {
					t.Fatal(err)
				}
				if len(tc.body) == 0 {
					assertCommonPacketAccepted(t, "play", reader, writer)
					return
				}
				packet := waitForWirePacket(t, reader, server.IDPlayDisconnect)
				assertWireDisconnect(t, reader, packet.Data, false, "disconnect.genericReason")
			})
		}
	}
}
