//go:build blackbox

package blackbox

import (
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestMalformedPendingConfigurationAckParity(t *testing.T) {
	const name = "PendingAck"
	jar := blackboxJar(t)
	t.Setenv("JAVA_TOOL_OPTIONS", strings.TrimSpace(os.Getenv("JAVA_TOOL_OPTIONS")+
		" -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true"))
	port := func(t *testing.T) int {
		t.Helper()
		p, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		return p
	}
	t.Run("official", func(t *testing.T) {
		addr, run, wait := vanillaConsole(t, jar, port(t), map[string]string{
			"view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
		}, map[string]string{"ops.json": opsJSONFor(name)}, t.TempDir())
		t.Cleanup(func() {
			run("stop")
			if code := wait(); code != 0 {
				t.Errorf("Java stop exit %d", code)
			}
		})
		checkMalformedPendingConfigurationAck(t, addr, name, func() { run("debugconfig config " + name) })
	})
	t.Run("go", func(t *testing.T) {
		var runtime *server.Server
		addr := startMcGoCfg(t, port(t), func(s *server.Server) {
			runtime = s
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.NetworkCompressionThreshold = -1
		})
		checkMalformedPendingConfigurationAck(t, addr, name, func() {
			if !runtime.BeginJavaReconfiguration(name) {
				t.Fatal("Go did not send Start Configuration")
			}
		})
	})
}

func checkMalformedPendingConfigurationAck(t *testing.T, addr, name string, begin func()) {
	t.Helper()
	actor, _ := appearanceJoin(t, addr, name, appearanceSettings(0x7f, 1), nil, nil)
	appearanceFence(t, actor, "pending-ack-ready", nil)
	begin()
	appearanceReadUntil(t, actor, func(packet protocol.Packet) bool {
		if packet.ID != server.IDPlayStartConfiguration {
			return false
		}
		if len(packet.Data) != 0 {
			t.Fatalf("Start Configuration body %x, want empty", packet.Data)
		}
		return true
	})
	appearanceWrite(t, actor, server.IDPlayConfigurationAcknowledgedSB, []byte{0x7f})
	if err := actor.pw.WritePacket(server.IDPlayConfigurationAcknowledgedSB, nil); err != nil {
		t.Logf("empty follow-up write: %v", err)
	}
	if err := actor.conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	packet, err := actor.pr.ReadPacket()
	if err != nil || packet.ID != server.IDConfigDisconnect {
		t.Fatalf("first packet after malformed acknowledgment = %#x %x, %v, want Configuration Disconnect", packet.ID, packet.Data, err)
	}
	checkConfigurationAckDisconnectReason(t, packet.Data, malformedConfigurationAckReason)
	next, err := actor.pr.ReadPacket()
	if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("packet after Configuration Disconnect = %#x, %v, want peer closure", next.ID, err)
	}
	t.Logf("malformed acknowledgment produced Configuration Disconnect followed by %v", err)
}
