//go:build blackbox

package blackbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"mc-go/internal/server"
)

func TestConfiguredPlayerLimitFlagParity(t *testing.T) {
	const watcher, withoutFlag, withFlag = "LimitWatcher", "LimitFlagFalse", "LimitFlagTrue"
	type operator struct {
		UUID                string `json:"uuid"`
		Name                string `json:"name"`
		Level               int    `json:"level"`
		BypassesPlayerLimit bool   `json:"bypassesPlayerLimit"`
	}
	ops, err := json.Marshal([]operator{
		{server.DashUUID(offlineUUIDBlackbox(withoutFlag)), withoutFlag, 4, false},
		{server.DashUUID(offlineUUIDBlackbox(withFlag)), withFlag, 4, true},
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
		}, map[string]string{"ops.json": string(ops)}, "")
		checkOperatorLimitFlag(t, addr, watcher, withoutFlag, withFlag)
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
			s.MaxPlayers = 1
			s.NetworkCompressionThreshold = -1
			s.ViewDistance, s.SimulationDistance = 2, 2
			if err := s.LoadAdminFiles(); err != nil {
				t.Fatal(err)
			}
		})
		checkOperatorLimitFlag(t, addr, watcher, withoutFlag, withFlag)
	})
}

func checkOperatorLimitFlag(t *testing.T, addr, watcherName, withoutFlag, withFlag string) {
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

	_, outcome = capacityLogin(t, addr, withoutFlag, "level-four false flag at capacity")
	if outcome != "Login" {
		t.Fatalf("false flag at capacity ended in %s, want Login Disconnect", outcome)
	}
	checkRoster("after false flag refusal", watcherRow)

	exempt, outcome := capacityLogin(t, addr, withFlag, "level-four true flag at capacity")
	if outcome != "Play" {
		t.Fatalf("true flag at capacity ended in %s, want Play admission", outcome)
	}
	appearanceFence(t, exempt, "true-limit-flag-operator-play", nil)
	visibilityPing(t, watcher, 8202, nil)
	checkRoster("true flag admitted at capacity", watcherRow, statusRow(withFlag))
	_ = exempt.conn.Close()
	checkRoster("true flag transport closed", watcherRow)

	_ = watcher.conn.Close()
	empty := waitForStatusVisibility(t, addr, func(s statusVisibilityFields) bool {
		return s.Players.Online == 0
	})
	if empty.Players.Max != 1 || empty.Players.Online != 0 {
		t.Fatalf("freed slot Status %d/%d, want 0/1", empty.Players.Online, empty.Players.Max)
	}
	admitted, outcome := capacityLogin(t, addr, withoutFlag, "same false flag operator with a free slot")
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
