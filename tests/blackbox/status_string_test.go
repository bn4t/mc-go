package blackbox

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"unicode/utf16"

	"mc-go/internal/server"
)

func TestStatusStringLengthParity(t *testing.T) {
	if os.Getenv(targetProp) != "" {
		t.Skip("status string parity configures an in-process mc-go server")
	}
	jar := blackboxJar(t)
	const maxUnits = 32767
	// With the fixture's version and player fields, the JSON around the
	// empty description takes 91 UTF-16 units on both servers.
	const motdUnits = maxUnits - 91
	supplementary := strings.Repeat("🌲", motdUnits/2)
	for _, fixture := range []struct {
		name string
		motd string
		fits bool
	}{
		{"three-byte BMP characters at limit", strings.Repeat("雪", motdUnits), true},
		{"supplementary characters at limit", supplementary, true},
		{"supplementary text one unit over limit", supplementary + "x", false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			port, ok := freePort()
			if !ok {
				t.Skip("loopback binds blocked in this environment")
			}
			vanilla, stop := startVanillaWithProbe(t, jar, port, map[string]string{"motd": fixture.motd}, nil, "", probeOfflineLogin)
			defer stop()
			port, ok = freePort()
			if !ok {
				t.Skip("no loopback port for mc-go")
			}
			mcgo := startMcGoWithProbe(t, port, func(s *server.Server) {
				s.MOTD = fixture.motd
			}, probeOfflineLogin)

			for _, peer := range []struct{ name, addr string }{{"vanilla", vanilla}, {"mc-go", mcgo}} {
				t.Run(peer.name, func(t *testing.T) {
					if fixture.fits {
						body := fetchStatusBody(t, peer.addr)
						units := len(utf16.Encode([]rune(body)))
						if len(body) <= maxUnits || units != maxUnits {
							t.Fatalf("expected a response larger than %d bytes with exactly %d UTF-16 units, got %d bytes and %d units", maxUnits, maxUnits, len(body), units)
						}
						var status struct {
							Description string `json:"description"`
						}
						if err := json.Unmarshal([]byte(body), &status); err != nil {
							t.Fatalf("status JSON: %v", err)
						}
						if status.Description != fixture.motd {
							t.Errorf("description differs from MOTD, got %d bytes, want %d", len(status.Description), len(fixture.motd))
						}
						t.Logf("received %d JSON bytes and %d UTF-16 units", len(body), units)
						return
					}

					conn, _, writer := client(t, peer.addr)
					defer conn.Close()
					if err := handshake(writer, server.NextStatus); err != nil {
						t.Fatal(err)
					}
					if err := writer.WritePacket(server.IDStatusRequest, nil); err != nil {
						t.Fatal(err)
					}
					var response [1]byte
					n, err := conn.Read(response[:])
					if n != 0 || (!errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET)) {
						t.Fatalf("status request read %x with error %v, want peer close without a reply", response[:n], err)
					}
				})
			}
		})
	}
}
