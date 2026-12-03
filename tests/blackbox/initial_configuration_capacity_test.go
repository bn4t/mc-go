//go:build blackbox

package blackbox

import (
	"testing"
	"time"

	"mc-go/internal/server"
)

func TestInitialConfigurationCapacityParity(t *testing.T) {
	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		addr, _, _ := vanillaConsole(t, jar, port, map[string]string{
			"max-players": "1", "view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
		}, nil, "")
		runInitialConfigurationCapacity(t, addr)
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			s.MaxPlayers = 1
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.NetworkCompressionThreshold = -1
		})
		runInitialConfigurationCapacity(t, addr)
	})
}

func runInitialConfigurationCapacity(t *testing.T, addr string) {
	t.Helper()
	t.Run("pending Login Success acknowledgment", func(t *testing.T) {
		checkInitialPendingCapacity(t, addr, false)
	})
	t.Run("pending Finish Configuration acknowledgment", func(t *testing.T) {
		checkInitialPendingCapacity(t, addr, true)
	})
}

func checkInitialPendingCapacity(t *testing.T, addr string, holdFinish bool) {
	t.Helper()
	const pendingName, otherName = "PendingCapacity", "LaterCapacity"
	conn, reader, writer := loginStart(t, addr, pendingName)
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(90 * time.Second)); err != nil {
		t.Fatal(err)
	}
	pending := playSession{conn: conn, pr: reader, pw: writer}
	uuid, name := readLoginSuccess(t, reader, writer, "initial pending")
	if name != pendingName || uuid != offlineUUIDBlackbox(pendingName) {
		t.Fatalf("pending Login identity = %s %x", name, uuid)
	}
	advanceToFinish := func() {
		t.Helper()
		appearanceWrite(t, pending, server.IDLoginAcknowledged, nil)
		appearanceWrite(t, pending, server.IDConfigClientInformation, appearanceSettings(0x7f, 1))
		finish, err := readCapacityConfiguration(pending, true, nil)
		if err != nil || finish.ID != server.IDConfigFinish || len(finish.Data) != 0 {
			t.Fatalf("pending Configuration packet %#x %x, error %v, want empty Finish", finish.ID, finish.Data, err)
		}
	}
	if holdFinish {
		advanceToFinish()
	}
	empty := fetchStatus(t, addr)
	if empty.Players.Online != 0 || empty.Players.Max != 1 || len(empty.Players.Sample) != 0 {
		t.Fatalf("Status while first connection is pending = %+v, want 0/1 and empty sample", empty.Players)
	}
	other, outcome := capacityLogin(t, addr, otherName, "second client while first is pending")
	if outcome != "Play" {
		t.Fatalf("second client outcome = %s, want Play", outcome)
	}
	visibilityPing(t, other, 8200, nil)
	row := statusSampleJSON{Name: otherName, ID: server.DashUUID(offlineUUIDBlackbox(otherName))}
	checkReentryStatus(t, addr, "second admitted before first acknowledgment", row)

	if !holdFinish {
		advanceToFinish()
	}
	appearanceWrite(t, pending, server.IDConfigFinishAck, nil)
	packet, err := pending.pr.ReadPacket()
	if err != nil || packet.ID != server.IDPlayDisconnect {
		t.Fatalf("first Play packet after Finish acknowledgment = %#x, error %v, want Disconnect", packet.ID, err)
	}
	logCapacityDisconnect(t, pending, "first client after Finish acknowledgment", "Play", packet)
	visibilityPing(t, other, 8201, nil)
	checkReentryStatus(t, addr, "second client remains admitted", row)
	_ = other.conn.Close()
	closed := waitForStatusVisibility(t, addr, func(status statusVisibilityFields) bool { return status.Players.Online == 0 })
	if closed.Players.Online != 0 || closed.Players.Max != 1 {
		t.Fatalf("terminal Status = %d/%d, want 0/1", closed.Players.Online, closed.Players.Max)
	}
}
