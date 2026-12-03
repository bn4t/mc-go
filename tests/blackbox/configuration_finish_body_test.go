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

func TestConfigurationFinishBodyParity(t *testing.T) {
	jar := blackboxJar(t)
	t.Run("vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked")
		}
		t.Setenv("JAVA_TOOL_OPTIONS", strings.TrimSpace(os.Getenv("JAVA_TOOL_OPTIONS")+
			" -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true"))
		addr, console, _ := vanillaConsole(t, jar, port, map[string]string{
			"view-distance": "2", "simulation-distance": "2",
			"network-compression-threshold": "-1",
		}, nil, "")
		checkConfigurationFinishBodies(t, addr, func(name string) bool {
			console("debugconfig config " + name)
			return true
		}, func(uuid [16]byte) bool {
			console("debugconfig unconfig " + server.DashUUID(uuid))
			return true
		})
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked")
		}
		var backend *server.Server
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			backend = s
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.NetworkCompressionThreshold = -1
			s.KeepAliveEvery = 2 * time.Second
		})
		checkConfigurationFinishBodies(t, addr, backend.BeginJavaReconfiguration, backend.FinishJavaReconfiguration)
	})
}

func checkConfigurationFinishBodies(t *testing.T, addr string, begin func(string) bool, finish func([16]byte) bool) {
	t.Helper()
	for _, phase := range []struct {
		name    string
		prepare func(*testing.T) (playSession, int32)
	}{
		{"initial", func(t *testing.T) (playSession, int32) {
			return initialConfigurationFinishPeer(t, addr, "InitialAckBody"), 0
		}},
		{"held", func(t *testing.T) (playSession, int32) {
			return heldConfigurationFinishPeer(t, addr, "HeldAckBody", begin, finish)
		}},
	} {
		t.Run(phase.name, func(t *testing.T) {
			t.Run("nonempty", func(t *testing.T) {
				peer, _ := phase.prepare(t)
				defer peer.conn.Close()
				appearanceWrite(t, peer, server.IDConfigFinishAck, []byte{0})
				t.Log("sent Finish Configuration acknowledgment body 00")
				checkConfigurationFinishClosure(t, peer)
			})
			t.Run("empty", func(t *testing.T) {
				peer, previousEntity := phase.prepare(t)
				defer peer.conn.Close()
				appearanceWrite(t, peer, server.IDConfigFinishAck, nil)
				id := readCapacityPlay(t, peer, "empty Finish acknowledgment")
				if id == 0 || id == previousEntity {
					t.Fatalf("Join Game entity %d after empty acknowledgment, previous %d", id, previousEntity)
				}
				visibilityPing(t, peer, 9501, nil)
				t.Logf("empty acknowledgment reached Play Pong on the same connection, entity %d", id)
			})
		})
	}
}

func initialConfigurationFinishPeer(t *testing.T, addr, name string) playSession {
	t.Helper()
	conn, pr, pw := loginStart(t, addr, name)
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(60 * time.Second)); err != nil {
		t.Fatal(err)
	}
	uuid, gotName := readLoginSuccess(t, pr, pw, name)
	if uuid != offlineUUIDBlackbox(name) || gotName != name {
		t.Fatalf("Login Success for %s returned %s %x", name, gotName, uuid)
	}
	peer := playSession{conn: conn, pr: pr, pw: pw}
	appearanceWrite(t, peer, server.IDLoginAcknowledged, nil)
	appearanceWrite(t, peer, server.IDConfigClientInformation, appearanceSettings(0x7f, 1))
	expectConfigurationFinish(t, peer, true)
	return peer
}

func heldConfigurationFinishPeer(t *testing.T, addr, name string, begin func(string) bool, finish func([16]byte) bool) (playSession, int32) {
	t.Helper()
	peer, oldEntity := appearanceJoin(t, addr, name, appearanceSettings(0x7f, 1), nil, nil)
	visibilityPing(t, peer, 9502, nil)
	if err := peer.conn.SetDeadline(time.Now().Add(60 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if !begin(name) {
		t.Fatal("server declined Configuration hold")
	}
	appearanceReadUntil(t, peer, func(p protocol.Packet) bool {
		if p.ID != server.IDPlayStartConfiguration {
			return false
		}
		if len(p.Data) != 0 {
			t.Fatalf("Start Configuration body %x, want empty", p.Data)
		}
		return true
	})
	appearanceWrite(t, peer, server.IDPlayConfigurationAcknowledgedSB, nil)
	appearanceWrite(t, peer, server.IDConfigKeepAliveSB, readConfigKeepAlive(t, peer.pr))
	t.Logf("Play entity %d acknowledged Start Configuration and echoed a Configuration keepalive", oldEntity)
	if !finish(offlineUUIDBlackbox(name)) {
		t.Fatal("server declined return from Configuration")
	}
	expectConfigurationFinish(t, peer, false)
	return peer, oldEntity
}

func expectConfigurationFinish(t *testing.T, peer playSession, initial bool) {
	t.Helper()
	p, err := readCapacityConfiguration(peer, initial, nil)
	if err != nil || p.ID != server.IDConfigFinish || len(p.Data) != 0 {
		t.Fatalf("expected empty Finish Configuration, got packet %#x body %x, error %v", p.ID, p.Data, err)
	}
	t.Logf("received empty Finish Configuration packet %#x", p.ID)
}

func checkConfigurationFinishClosure(t *testing.T, peer playSession) {
	t.Helper()
	p, err := peer.pr.ReadPacket()
	if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("nonempty acknowledgment got packet %#x body %x, error %v, want closure", p.ID, p.Data, err)
	}
	t.Logf("nonempty acknowledgment closed before a reply (%v)", err)
}
