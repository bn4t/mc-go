package blackbox

import (
	"errors"
	"io"
	"net"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestUnregisteredPacketPhaseParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range []struct {
				name       string
				disconnect int32
			}{
				{"handshake", -1},
				{"status", -1},
				{"login", server.IDLoginDisconnect},
				{"login_after_success", -1},
				{"configuration", server.IDConfigDisconnect},
				{"finish_configuration", -1},
			} {
				t.Run(tc.name, func(t *testing.T) {
					var conn net.Conn
					var pr *protocol.Reader
					var pw *protocol.Writer
					switch tc.name {
					case "handshake", "status", "login":
						conn, pr, pw = client(t, target.addr)
						defer conn.Close()
						if tc.name == "status" {
							if err := handshake(pw, server.NextStatus); err != nil {
								t.Fatal(err)
							}
						}
						if tc.name == "login" {
							if err := handshake(pw, server.NextLogin); err != nil {
								t.Fatal(err)
							}
						}
					case "login_after_success", "configuration", "finish_configuration":
						conn, pr, pw = loginStart(t, target.addr, "UnknownWire")
						defer conn.Close()
						readLoginSuccess(t, pr, pw, target.name)
						if tc.name == "login_after_success" {
							break
						}
						if err := pw.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
							t.Fatal(err)
						}
						scanConfigForKnownPacks(t, target.name, pr)
						if tc.name == "finish_configuration" {
							sendKnownPacks(t, pw, "99.9-test")
							waitForWirePacket(t, pr, server.IDConfigFinish)
						}
					}
					if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
						t.Fatal(err)
					}
					if err := pw.WritePacket(0x7f, nil); err != nil {
						t.Fatal(err)
					}
					if tc.disconnect >= 0 {
						p := waitForWirePacket(t, pr, tc.disconnect)
						assertWireDisconnect(t, pr, p.Data, tc.name == "login", "disconnect.genericReason")
						return
					}
					p, err := pr.ReadPacket()
					if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
						t.Fatalf("expected connection close, got packet %#x (%x), %v", p.ID, p.Data, err)
					}
				})
			}
		})
	}
}
