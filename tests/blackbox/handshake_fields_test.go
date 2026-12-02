package blackbox

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"syscall"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestHandshakeFieldBoundsParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()
	var ping protocol.Buffer
	ping.Long(42)
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, scenario := range []struct {
				name, address string
				port          uint16
				trailing      bool
				accepted      bool
			}{
				{name: "empty address and zero port", accepted: true},
				{name: "255 ASCII units", address: strings.Repeat("a", 255), port: 65535, accepted: true},
				{name: "256 ASCII units", address: strings.Repeat("a", 256), port: 25565},
				{name: "255 three-byte characters", address: strings.Repeat("界", 255), port: 25565, accepted: true},
				{name: "255 mixed UTF-16 units", address: strings.Repeat("🌐", 127) + "x", port: 25565, accepted: true},
				{name: "256 supplementary UTF-16 units", address: strings.Repeat("🌐", 128), port: 25565},
				{name: "extra handshake byte", address: "localhost", port: 25565, trailing: true},
			} {
				t.Run(scenario.name, func(t *testing.T) {
					c, pr, _ := client(t, target.addr)
					defer c.Close()
					var handshake protocol.Buffer
					handshake.VarInt(server.ProtocolVersion)
					handshake.String(scenario.address)
					handshake.UShort(scenario.port)
					handshake.VarInt(server.NextStatus)
					if scenario.trailing {
						handshake.Byte(0)
					}
					var requests bytes.Buffer
					pw := protocol.NewWriter(&requests)
					if err := pw.WritePacket(server.IDHandshake, handshake.Bytes()); err != nil {
						t.Fatal(err)
					}
					if err := pw.WritePacket(server.IDPingRequest, ping.Bytes()); err != nil {
						t.Fatal(err)
					}
					if n, err := c.Write(requests.Bytes()); n != requests.Len() || err != nil {
						t.Fatalf("wrote %d of %d request bytes, error %v", n, requests.Len(), err)
					}
					p, err := pr.ReadPacket()
					if scenario.accepted {
						if err != nil || p.ID != server.IDPongResponse || !bytes.Equal(p.Data, ping.Bytes()) {
							t.Fatalf("ping after handshake = %#x %x, error %v", p.ID, p.Data, err)
						}
					} else if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
						t.Fatalf("expected peer close, received packet %#x with %d bytes, error %v", p.ID, len(p.Data), err)
					}
				})
			}
		})
	}
}
