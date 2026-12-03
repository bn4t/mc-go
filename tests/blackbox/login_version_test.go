//go:build blackbox

package blackbox

import (
	"errors"
	"io"
	"syscall"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestLoginVersionRejectionParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{
		"view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
	}, nil, func(s *server.Server) {
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.NetworkCompressionThreshold = -1
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"official", targets.vanilla}, {"go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, version := range []int32{774, 777} {
				checkUnsupportedLoginVersion(t, target.addr, version)
			}
			peer, result := capacityLogin(t, target.addr, "VersionControl", "supported protocol")
			if result != "Play" {
				t.Fatalf("supported protocol reached %s", result)
			}
			visibilityPing(t, peer, 77601, nil)
		})
	}
}

func checkUnsupportedLoginVersion(t *testing.T, addr string, version int32) {
	t.Helper()
	conn, pr, pw := client(t, addr)
	defer conn.Close()
	var handshake protocol.Buffer
	handshake.VarInt(version)
	handshake.String("localhost")
	handshake.UShort(25565)
	handshake.VarInt(server.NextLogin)
	if err := pw.WritePacket(server.IDHandshake, handshake.Bytes()); err != nil {
		t.Fatal(err)
	}
	packet, err := pr.ReadPacket()
	if err != nil || packet.ID != server.IDLoginDisconnect {
		t.Fatalf("protocol %d first packet after Handshake %#x %x, error %v", version, packet.ID, packet.Data, err)
	}
	r := protocol.NewPacketReader(packet.Data)
	reason, err := r.String()
	const want = `{"translate":"multiplayer.disconnect.incompatible","with":["26.2"]}`
	if err != nil || r.Remaining() != 0 || reason != want {
		t.Fatalf("protocol %d Login Disconnect = %q, error %v, want %q", version, reason, err, want)
	}
	next, err := pr.ReadPacket()
	if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("protocol %d next packet %#x instead of closure, %v", version, next.ID, err)
	}
	t.Logf("protocol %d first packet after Handshake was Login Disconnect %s followed by closure", version, reason)
}
