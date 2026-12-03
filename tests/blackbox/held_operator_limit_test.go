//go:build blackbox

package blackbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestHeldOperatorLimitFlagParity(t *testing.T) {
	const actor, watcher = "HeldLimitActor", "HeldLimitWatch"
	ops, err := json.Marshal([]playerLimitOperator{{
		UUID: server.DashUUID(offlineUUIDBlackbox(actor)), Name: actor, Level: 4, BypassesPlayerLimit: true,
	}})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		t.Setenv("JAVA_TOOL_OPTIONS", strings.TrimSpace(os.Getenv("JAVA_TOOL_OPTIONS")+
			" -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true"))
		addr, console, _ := vanillaConsole(t, jar, port,
			map[string]string{"view-distance": "2", "simulation-distance": "2", "max-players": "1"},
			map[string]string{"ops.json": string(ops)}, "")
		checkHeldOperatorLimitFlag(t, addr, actor, watcher, func() {
			console("debugconfig config " + actor)
		}, func(uuid [16]byte) {
			console("debugconfig unconfig " + server.DashUUID(uuid))
		})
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
		var backend *server.Server
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			backend = s
			s.ServerDir = dir
			s.OpsRequired = true
			s.MaxPlayers = 1
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.KeepAliveEvery = 2 * time.Second
			if err := s.LoadAdminFiles(); err != nil {
				t.Fatal(err)
			}
		})
		checkHeldOperatorLimitFlag(t, addr, actor, watcher, func() {
			if !backend.BeginJavaReconfiguration(actor) {
				t.Fatal("server declined the actor's Configuration hold")
			}
		}, func(uuid [16]byte) {
			if !backend.FinishJavaReconfiguration(uuid) {
				t.Fatal("server declined the held UUID's return request")
			}
		})
	})
}

func checkHeldOperatorLimitFlag(t *testing.T, addr, actorName, watcherName string, begin func(), finish func([16]byte)) {
	t.Helper()
	settings := appearanceSettings(0x7f, 1)
	watcher, _ := appearanceJoin(t, addr, watcherName, settings, nil, nil)
	visibilityPing(t, watcher, 8301, nil)
	watcherRow := statusSampleJSON{Name: watcherName, ID: server.DashUUID(offlineUUIDBlackbox(watcherName))}
	checkReentryStatus(t, addr, "watcher fills ordinary slot", watcherRow)
	if status := fetchStatus(t, addr); status.Players.Online != 1 || status.Players.Max != 1 {
		t.Fatalf("watcher occupies %d/%d, want 1/1", status.Players.Online, status.Players.Max)
	}

	actor, beforeID := appearanceJoin(t, addr, actorName, settings, nil, nil)
	appearanceFence(t, actor, "held-limit-actor-before", nil)
	profile := offlineUUIDBlackbox(actorName)
	actorRow := statusSampleJSON{Name: actorName, ID: server.DashUUID(profile)}
	checkReentryStatus(t, addr, "flagged actor first Play at capacity", watcherRow, actorRow)
	if err := actor.conn.SetDeadline(time.Now().Add(70 * time.Second)); err != nil {
		t.Fatal(err)
	}

	begin()
	appearanceReadUntil(t, actor, func(p protocol.Packet) bool {
		if p.ID != server.IDPlayStartConfiguration {
			return false
		}
		if len(p.Data) != 0 {
			t.Fatalf("Start Configuration body %x, want empty", p.Data)
		}
		return true
	})
	appearanceWrite(t, actor, server.IDPlayConfigurationAcknowledgedSB, nil)
	appearanceWrite(t, actor, server.IDConfigKeepAliveSB, readConfigKeepAlive(t, actor.pr))
	t.Log("actor received Start Configuration, acknowledged it and echoed held Configuration Keep Alive")
	visibilityPing(t, watcher, 8302, nil)
	checkReentryStatus(t, addr, "acknowledged actor hold", watcherRow)

	finish(profile)
	p, err := readCapacityConfiguration(actor, false, nil)
	if err != nil || p.ID != server.IDConfigFinish {
		t.Fatalf("actor return Configuration packet %#x, error %v, want Finish", p.ID, err)
	}
	appearanceWrite(t, actor, server.IDConfigFinishAck, nil)
	t.Log("actor received empty Finish Configuration and sent its acknowledgment")
	afterID := readCapacityPlay(t, actor, "flagged actor return at capacity")
	if afterID == 0 || afterID == beforeID {
		t.Fatalf("flagged actor returned with entity ID %d, want a fresh Play entity after %d", afterID, beforeID)
	}
	appearanceFence(t, actor, "held-limit-actor-resumed", nil)
	checkReentryStatus(t, addr, "flagged actor resumed at capacity", watcherRow, actorRow)
	status := fetchStatus(t, addr)
	if status.Players.Online != 2 || status.Players.Max != 1 {
		t.Fatalf("reentry Status %d/%d, want 2/1", status.Players.Online, status.Players.Max)
	}
	t.Logf("flagged return entity %d -> %d and Status 2/1", beforeID, afterID)
	_ = actor.conn.Close()
	visibilityPing(t, watcher, 8303, nil)
	checkReentryStatus(t, addr, "after actor cleanup", watcherRow)
	_ = watcher.conn.Close()
	empty := waitForStatusVisibility(t, addr, func(s statusVisibilityFields) bool {
		return s.Players.Online == 0
	})
	if empty.Players.Online != 0 || empty.Players.Max != 1 {
		t.Fatalf("terminal Status %d/%d, want 0/1", empty.Players.Online, empty.Players.Max)
	}
	t.Log("terminal Status 0/1")
}
