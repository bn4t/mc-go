//go:build blackbox

package blackbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const (
	heldProfileBanOperator = "HeldBanOp"
	heldProfileBanActor    = "HeldBanActor"
	heldProfileBanDefault  = "HeldBanDefault"
	heldProfileBanLiteral  = "Held configuration ban sample"
)

func TestHeldConfigurationProfileBanParity(t *testing.T) {
	var cache []map[string]string
	for _, name := range []string{heldProfileBanOperator, heldProfileBanActor, heldProfileBanDefault} {
		cache = append(cache, map[string]string{
			"name": name, "uuid": server.DashUUID(offlineUUIDBlackbox(name)),
			"expiresOn": "2099-01-01 00:00:00 +0000",
		})
	}
	raw, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"ops.json":       opsJSONFor(heldProfileBanOperator),
		"whitelist.json": "[]",
		"usercache.json": string(raw),
	}
	port := func(t *testing.T) int {
		t.Helper()
		p, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		return p
	}
	t.Run("official", func(t *testing.T) {
		jar := blackboxJar(t)
		t.Setenv("JAVA_TOOL_OPTIONS", strings.TrimSpace(os.Getenv("JAVA_TOOL_OPTIONS")+
			" -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true"))
		dir := t.TempDir()
		addr, console, _ := vanillaConsole(t, jar, port(t), map[string]string{
			"max-players": "3", "view-distance": "2", "simulation-distance": "2",
			"network-compression-threshold": "-1", "enforce-whitelist": "false", "white-list": "false",
		}, files, dir)
		checkHeldProfileBans(t, addr, dir, func(name string) {
			console("debugconfig config " + name)
		}, func(profile [16]byte) {
			console("debugconfig unconfig " + server.DashUUID(profile))
		})
	})
	t.Run("mc-go", func(t *testing.T) {
		dir := t.TempDir()
		for name, contents := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		var backend *server.Server
		addr := startMcGoCfg(t, port(t), func(s *server.Server) {
			backend = s
			s.ServerDir, s.OpsRequired = dir, true
			s.MaxPlayers, s.ViewDistance, s.SimulationDistance = 3, 2, 2
			s.NetworkCompressionThreshold = -1
			s.KeepAliveEvery = 2 * time.Second
			if err := s.LoadAdminFiles(); err != nil {
				t.Fatal(err)
			}
		})
		checkHeldProfileBans(t, addr, dir, func(name string) {
			if !backend.BeginJavaReconfiguration(name) {
				t.Fatalf("Go declined the Configuration hold for %s", name)
			}
		}, func(profile [16]byte) {
			if !backend.FinishJavaReconfiguration(profile) {
				t.Fatalf("Go declined the Configuration return request for %s", server.DashUUID(profile))
			}
		})
	})
}

func checkHeldProfileBans(t *testing.T, addr, dir string, begin func(string), finish func([16]byte)) {
	t.Helper()
	op, outcome := capacityLogin(t, addr, heldProfileBanOperator, "profile ban operator")
	if outcome != "Play" {
		t.Fatalf("operator outcome %s, want Play", outcome)
	}
	defer op.conn.Close()
	if err := op.conn.SetDeadline(time.Now().Add(180 * time.Second)); err != nil {
		t.Fatal(err)
	}
	opRow := offlineStatusSample(heldProfileBanOperator)
	checkReentryStatus(t, addr, "operator admitted with whitelist disabled", opRow)
	if got := fetchStatus(t, addr).Players.Max; got != 3 {
		t.Fatalf("Status maximum=%d, want 3", got)
	}

	cases := []struct {
		label, actor, banCommand, banReceipt string
		disconnectArgs                       nbt.List
	}{
		{label: "unbanned", actor: heldProfileBanActor},
		{
			label: "literal", actor: heldProfileBanActor,
			banCommand: "ban " + heldProfileBanActor + " " + heldProfileBanLiteral, banReceipt: heldProfileBanLiteral,
			disconnectArgs: nbt.List{Elem: nbt.TagString, Items: []any{heldProfileBanLiteral}},
		},
		{
			label: "default", actor: heldProfileBanDefault,
			banCommand: "ban " + heldProfileBanDefault, banReceipt: lateBanDefaultReason,
			disconnectArgs: nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"translate": lateBanDefaultReason}}},
		},
	}
	wantRecords := map[statusSampleJSON]string{}
	for _, tc := range cases {
		actorRow := offlineStatusSample(tc.actor)
		t.Run(tc.label, func(t *testing.T) {
			actor, outcome := capacityLogin(t, addr, tc.actor, tc.label+" initial admission")
			if outcome != "Play" {
				t.Fatalf("initial actor outcome %s, want Play", outcome)
			}
			defer actor.conn.Close()
			if err := actor.conn.SetDeadline(time.Now().Add(100 * time.Second)); err != nil {
				t.Fatal(err)
			}
			visibilityPing(t, actor, 9410, nil)
			checkReentryStatus(t, addr, tc.label+" pre-hold", opRow, actorRow)
			begin(tc.actor)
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
			keepalive, done := make(chan struct{}, 1), make(chan pendingBanFrame, 1)
			go func() {
				p, err := readCapacityConfiguration(actor, false, keepalive)
				done <- pendingBanFrame{packet: p, err: err}
			}()
			waitHeldProfileBanKeepalive(t, "acknowledged hold", keepalive, done)
			checkReentryStatus(t, addr, tc.label+" acknowledged hold", opRow)

			if tc.banCommand != "" {
				checkAdminCommandReply(t, op, tc.banCommand, "commands.ban.success", tc.actor, tc.banReceipt)
				visibilityPing(t, op, 9411, nil)
				checkReentryStatus(t, addr, tc.label+" after ban, before Finish", opRow)
				// Clear any already queued keepalive before requiring another.
				select {
				case <-keepalive:
				default:
				}
				waitHeldProfileBanKeepalive(t, "after ban receipt and before Finish", keepalive, done)
			}
			finish(offlineUUIDBlackbox(tc.actor))
			frame := <-done
			if frame.err != nil || frame.packet.ID != server.IDConfigFinish || len(frame.packet.Data) != 0 {
				t.Fatalf("expected empty Finish after return request, got %#x %x error=%v", frame.packet.ID, frame.packet.Data, frame.err)
			}
			t.Log("received empty Finish Configuration")
			if tc.banCommand != "" {
				checkProfileBanFinish(t, actor, readPendingBanFrame(actor), tc.label+" held profile ban", tc.disconnectArgs)
				checkReentryStatus(t, addr, tc.label+" after denial", opRow)
				return
			}

			appearanceWrite(t, actor, server.IDConfigFinishAck, nil)
			p, err := actor.pr.ReadPacket()
			if err != nil || p.ID != server.IDPlayJoinGame {
				t.Fatalf("unbanned first Play packet %#x %x error=%v, want Join Game", p.ID, p.Data, err)
			}
			id, err := protocol.NewPacketReader(p.Data).Int()
			if err != nil || id <= 0 {
				t.Fatalf("invalid unbanned Join Game body %x error=%v", p.Data, err)
			}
			visibilityPing(t, actor, 9412, nil)
			t.Logf("unbanned first Play Join Game entity %d and matching Pong", id)
			checkReentryStatus(t, addr, "unbanned returned to Play", opRow, actorRow)
		})
		visibilityPing(t, op, 9413, nil)
		checkReentryStatus(t, addr, tc.label+" after actor cleanup", opRow)

		if tc.banCommand != "" {
			reason := tc.disconnectArgs.Items[0]
			checkEarlyProfileBanReply(t, addr, tc.actor, reason)
			checkReentryStatus(t, addr, tc.label+" fresh Login denial with spare capacity", opRow)
			persisted := ""
			if literal, ok := reason.(string); ok {
				persisted = strconv.Quote(literal)
			}
			wantRecords[actorRow] = persisted
		}
	}
	checkProfileBanRecords(t, dir, wantRecords)
}

func waitHeldProfileBanKeepalive(t *testing.T, phase string, keepalive <-chan struct{}, done <-chan pendingBanFrame) {
	t.Helper()
	select {
	case <-keepalive:
		t.Logf("%s received and echoed a typed Configuration KeepAlive", phase)
	case frame := <-done:
		t.Fatalf("%s Configuration ended early with packet %#x %x error=%v", phase, frame.packet.ID, frame.packet.Data, frame.err)
	case <-time.After(35 * time.Second):
		t.Fatalf("%s no Configuration KeepAlive witnessed", phase)
	}
}
