package blackbox

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"syscall"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func probeOfflineLogin(addr string) bool {
	r := conformance.Run(context.Background(), conformance.Config{
		Endpoint: addr, Protocol: 776, Username: "NoStatusProbe", Timeout: 3 * time.Second,
		Capabilities: []string{"offline-login"},
	})
	return r.ExitCode() == 0
}

func TestStatusDisabledAllowsLoginParity(t *testing.T) {
	if os.Getenv(targetProp) != "" {
		t.Skip("disabled status parity configures an in-process mc-go server")
	}
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	vanilla, stop := startVanillaWithProbe(t, jar, port, map[string]string{"enable-status": "false"}, nil, "", probeOfflineLogin)
	defer stop()
	port, ok = freePort()
	if !ok {
		t.Skip("no loopback port for mc-go")
	}
	mcgo := startMcGoWithProbe(t, port, blackboxProperties(t, "enable-status=false\n"), probeOfflineLogin)

	var ping protocol.Buffer
	ping.Long(12345)
	for _, peer := range []struct{ name, addr string }{{"vanilla", vanilla}, {"mc-go", mcgo}} {
		t.Run(peer.name, func(t *testing.T) {
			for _, probe := range []struct {
				name string
				id   int32
				body []byte
			}{
				{"handshake only", -1, nil},
				{"status request", server.IDStatusRequest, nil},
				{"ping request", server.IDPingRequest, ping.Bytes()},
			} {
				t.Run(probe.name, func(t *testing.T) {
					conn, reader, _ := client(t, peer.addr)
					defer conn.Close()
					var request bytes.Buffer
					writer := protocol.NewWriter(&request)
					if err := handshake(writer, server.NextStatus); err != nil {
						t.Fatal(err)
					}
					if probe.id >= 0 {
						if err := writer.WritePacket(probe.id, probe.body); err != nil {
							t.Fatal(err)
						}
					}
					if n, err := conn.Write(request.Bytes()); n != request.Len() || err != nil {
						t.Fatalf("wrote %d of %d request bytes, error %v", n, request.Len(), err)
					}
					packet, err := reader.ReadPacket()
					if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
						t.Fatalf("expected peer close after Status intent, received %#x, error %v", packet.ID, err)
					}
				})
			}
			t.Run("ordinary play login", func(t *testing.T) {
				openStatusPlayer(t, peer.addr, "NoStatusPlayer")
			})
		})
	}
}
