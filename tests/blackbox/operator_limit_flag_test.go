//go:build blackbox

package blackbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"mc-go/internal/server"
)

type playerLimitOperator struct {
	UUID                string `json:"uuid"`
	Name                string `json:"name"`
	Level               int    `json:"level"`
	BypassesPlayerLimit bool   `json:"bypassesPlayerLimit"`
}

func TestConfiguredPlayerLimitFlagParity(t *testing.T) {
	configuredPlayerLimitFlagParity(t, server.NextLogin)
}

func TestConfiguredTransferPlayerLimitFlagParity(t *testing.T) {
	configuredPlayerLimitFlagParity(t, server.NextTransfer)
}

func configuredPlayerLimitFlagParity(t *testing.T, intent int32) {
	t.Helper()
	const watcher, withoutFlag, withFlag = "LimitWatcher", "LimitFlagFalse", "LimitFlagTrue"
	acceptsTransfers := intent == server.NextTransfer
	ops, err := json.Marshal([]playerLimitOperator{
		{UUID: server.DashUUID(offlineUUIDBlackbox(withoutFlag)), Name: withoutFlag, Level: 4},
		{UUID: server.DashUUID(offlineUUIDBlackbox(withFlag)), Name: withFlag, Level: 4, BypassesPlayerLimit: true},
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		addr, _, _ := vanillaConsole(t, jar, port, map[string]string{
			"max-players": "1", "view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
			"accepts-transfers": strconv.FormatBool(acceptsTransfers),
		}, map[string]string{"ops.json": string(ops)}, "")
		checkOperatorLimitFlag(t, addr, watcher, withoutFlag, withFlag, intent)
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "ops.json"), ops, 0o600); err != nil {
			t.Fatal(err)
		}
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			s.ServerDir = dir
			s.OpsRequired = true
			s.AcceptsTransfers = acceptsTransfers
			s.MaxPlayers = 1
			s.NetworkCompressionThreshold = -1
			s.ViewDistance, s.SimulationDistance = 2, 2
			if err := s.LoadAdminFiles(); err != nil {
				t.Fatal(err)
			}
		})
		checkOperatorLimitFlag(t, addr, watcher, withoutFlag, withFlag, intent)
	})
}

func checkOperatorLimitFlag(t *testing.T, addr, watcherName, withoutFlag, withFlag string, intent int32) {
	t.Helper()
	statusRow := func(name string) statusSampleJSON {
		return statusSampleJSON{Name: name, ID: server.DashUUID(offlineUUIDBlackbox(name))}
	}
	checkRoster := func(phase string, want ...statusSampleJSON) {
		t.Helper()
		checkReentryStatus(t, addr, phase, want...)
		status := fetchStatus(t, addr)
		if status.Players.Max != 1 || status.Players.Online != len(want) {
			t.Fatalf("%s Status %d/%d, want %d/1", phase, status.Players.Online, status.Players.Max, len(want))
		}
		t.Logf("%s Status online/max=%d/%d", phase, status.Players.Online, status.Players.Max)
	}

	watcher, outcome := capacityLogin(t, addr, watcherName, "ordinary watcher")
	if outcome != "Play" {
		t.Fatalf("watcher Login ended in %s, want Play", outcome)
	}
	visibilityPing(t, watcher, 8201, nil)
	watcherRow := statusRow(watcherName)
	checkRoster("watcher occupies configured slot", watcherRow)

	_, outcome = capacityLoginIntent(t, addr, withoutFlag, "level-four false flag at capacity", intent)
	if outcome != "Login" {
		t.Fatalf("false flag at capacity ended in %s, want Login Disconnect", outcome)
	}
	checkRoster("after false flag refusal", watcherRow)

	exempt, outcome := capacityLoginIntent(t, addr, withFlag, "level-four true flag at capacity", intent)
	if outcome != "Play" {
		t.Errorf("true flag at capacity ended in %s, want Play admission", outcome)
		checkRoster("after true flag refusal", watcherRow)
	} else {
		appearanceFence(t, exempt, "true-limit-flag-operator-play", nil)
		visibilityPing(t, watcher, 8202, nil)
		checkRoster("true flag admitted at capacity", watcherRow, statusRow(withFlag))
		_ = exempt.conn.Close()
		checkRoster("true flag transport closed", watcherRow)
	}

	_ = watcher.conn.Close()
	empty := waitForStatusVisibility(t, addr, func(s statusVisibilityFields) bool {
		return s.Players.Online == 0
	})
	if empty.Players.Max != 1 || empty.Players.Online != 0 {
		t.Fatalf("freed slot Status %d/%d, want 0/1", empty.Players.Online, empty.Players.Max)
	}
	admitted, outcome := capacityLoginIntent(t, addr, withoutFlag, "same false flag operator with a free slot", intent)
	if outcome != "Play" {
		t.Fatalf("false flag free-slot control ended in %s, want Play", outcome)
	}
	appearanceFence(t, admitted, "false-limit-flag-operator-play", nil)
	checkRoster("false flag admitted with capacity", statusRow(withoutFlag))
	_ = admitted.conn.Close()
	empty = waitForStatusVisibility(t, addr, func(s statusVisibilityFields) bool {
		return s.Players.Online == 0
	})
	if empty.Players.Max != 1 || empty.Players.Online != 0 {
		t.Fatalf("terminal Status %d/%d, want 0/1", empty.Players.Online, empty.Players.Max)
	}
	t.Log("terminal Status 0/1 after the free-slot operator closed")
}
