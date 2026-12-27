package blackbox

import (
	"net"
	"os"
	"strconv"
	"testing"

	"mc-go/internal/server"
)

// Exercise the live port through setup, readiness, concurrent listeners
// and teardown. No listener may borrow the port between those phases.
func TestBlackboxListenerReservation(t *testing.T) {
	if os.Getenv(targetProp) != "" {
		t.Skip("requires local listeners")
	}
	blackboxJar(t)
	var addresses []string
	if !t.Run("simultaneous", func(t *testing.T) {
		for i := 0; i < 2; i++ {
			var configured, probed string
			address := startMcGoWithProbe(t, 0, func(s *server.Server) {
				configured = s.Addr
				host, text, err := net.SplitHostPort(configured)
				port, parseErr := strconv.Atoi(text)
				if err != nil || parseErr != nil || host != "127.0.0.1" || port <= 0 {
					t.Fatalf("configuration saw unbound address %q", configured)
				}
				if other, err := net.Listen("tcp", configured); err == nil {
					other.Close()
					t.Fatalf("port could be taken during configuration: %s", configured)
				}
			}, func(addr string) bool {
				probed = addr
				return probeStatus(addr)
			})
			if address != configured || address != probed {
				t.Fatalf("configured %q probed %q returned %q", configured, probed, address)
			}
			addresses = append(addresses, address)
		}
		if addresses[0] == addresses[1] {
			t.Fatal("shared listener")
		}
		for _, addr := range addresses {
			if !probeStatus(addr) {
				t.Fatalf("lost listener %s", addr)
			}
		}
	}) {
		return
	}
	if len(addresses) != 2 {
		t.Fatalf("started %d local servers", len(addresses))
	}
	for _, addr := range addresses {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatalf("listener not released %s: %v", addr, err)
		}
		ln.Close()
	}
}
