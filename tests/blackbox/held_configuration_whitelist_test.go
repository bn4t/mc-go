//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const (
	heldWhitelistOperator = "HeldWhiteOp"
	heldWhitelistActor    = "HeldWhiteActor"
	heldWhitelistExempt   = "HeldWhiteExempt"
	heldWhitelistReason   = "multiplayer.disconnect.not_whitelisted"
)

func TestHeldConfigurationWhitelistParity(t *testing.T) {
	marshal := func(value any) string {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	var entries, cache []map[string]string
	for _, name := range []string{heldWhitelistOperator, heldWhitelistActor, heldWhitelistExempt} {
		profile := offlineStatusSample(name)
		entries = append(entries, map[string]string{"uuid": profile.ID, "name": profile.Name})
		cache = append(cache, map[string]string{"uuid": profile.ID, "name": profile.Name, "expiresOn": "2099-01-01 00:00:00 +0000"})
	}
	files := map[string]string{
		"ops.json": marshal([]playerLimitOperator{
			{Name: heldWhitelistOperator, UUID: offlineStatusSample(heldWhitelistOperator).ID, Level: 4},
			{Name: heldWhitelistExempt, UUID: offlineStatusSample(heldWhitelistExempt).ID, Level: 4},
		}),
		"whitelist.json": marshal(entries),
		"usercache.json": marshal(cache),
	}
	port := func(t *testing.T) int {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		return port
	}
	t.Run("official", func(t *testing.T) {
		jar := blackboxJar(t)
		t.Setenv("JAVA_TOOL_OPTIONS", strings.TrimSpace(os.Getenv("JAVA_TOOL_OPTIONS")+
			" -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true"))
		addr, console, _ := vanillaConsole(t, jar, port(t), map[string]string{
			"max-players": "3", "view-distance": "2", "simulation-distance": "2",
			"network-compression-threshold": "-1", "enforce-whitelist": "false", "white-list": "false",
		}, files, "")
		checkHeldConfigurationWhitelist(t, addr, func(name string) {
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
		checkHeldConfigurationWhitelist(t, addr, func(name string) {
			if !backend.BeginJavaReconfiguration(name) {
				t.Fatal("Go declined the ordinary admitted actor's Configuration hold")
			}
		}, func(profile [16]byte) {
			if !backend.FinishJavaReconfiguration(profile) {
				t.Fatal("Go declined the ordinary actor's Configuration return request")
			}
		})
	})
}

func checkHeldConfigurationWhitelist(t *testing.T, addr string, begin func(string), finish func([16]byte)) {
	t.Helper()
	op, outcome := capacityLogin(t, addr, heldWhitelistOperator, "whitelist operator")
	if outcome != "Play" {
		t.Fatalf("operator ended in %s, want Play", outcome)
	}
	defer op.conn.Close()
	if err := op.conn.SetDeadline(time.Now().Add(135 * time.Second)); err != nil {
		t.Fatal(err)
	}
	checkAdminCommandReply(t, op, "whitelist on", "commands.whitelist.enabled")
	opStatus := offlineStatusSample(heldWhitelistOperator)
	checkReentryStatus(t, addr, "whitelist enabled, operator admitted", opStatus)
	if got := fetchStatus(t, addr).Players.Max; got != 3 {
		t.Fatalf("Status maximum=%d, want spare capacity at 3", got)
	}
	for _, row := range []struct {
		label, name        string
		remove, disconnect bool
	}{
		{label: "listed control", name: heldWhitelistActor},
		{label: "removed while held", name: heldWhitelistActor, remove: true, disconnect: true},
		{label: "configured operator removed while held", name: heldWhitelistExempt, remove: true},
	} {
		mode := row.label
		actorStatus := offlineStatusSample(row.name)
		actor, outcome := capacityLogin(t, addr, row.name, mode+" actor initial admission")
		if outcome != "Play" {
			t.Fatalf("%s initial actor outcome %s, want Play", mode, outcome)
		}
		if err := actor.conn.SetDeadline(time.Now().Add(75 * time.Second)); err != nil {
			t.Fatal(err)
		}
		visibilityPing(t, actor, 9300, nil)
		checkReentryStatus(t, addr, mode+" pre-hold", opStatus, actorStatus)
		begin(row.name)
		appearanceReadUntil(t, actor, func(p protocol.Packet) bool {
			if p.ID != server.IDPlayStartConfiguration {
				return false
			}
			if len(p.Data) != 0 {
				t.Fatalf("%s Start Configuration body %x, want empty", mode, p.Data)
			}
			return true
		})
		appearanceWrite(t, actor, server.IDPlayConfigurationAcknowledgedSB, nil)
		type configResult struct {
			packet protocol.Packet
			err    error
		}
		keepalive, done := make(chan struct{}, 1), make(chan configResult, 1)
		go func() {
			p, err := readCapacityConfiguration(actor, false, keepalive)
			done <- configResult{p, err}
		}()
		select {
		case <-keepalive:
			t.Logf("%s Start Configuration acknowledged, typed Configuration KeepAlive echoed", mode)
		case r := <-done:
			t.Fatalf("%s Configuration ended before keepalive with packet %#x %x and error %v", mode, r.packet.ID, r.packet.Data, r.err)
		case <-time.After(35 * time.Second):
			t.Fatalf("%s no Configuration keepalive witnessed", mode)
		}
		checkReentryStatus(t, addr, mode+" acknowledged hold", opStatus)

		if row.remove {
			checkAdminCommandReply(t, op, "whitelist remove "+row.name, "commands.whitelist.remove.success", row.name)
			checkReentryStatus(t, addr, mode+" after operator receipt and before Finish", opStatus)
		}
		finish(offlineUUIDBlackbox(row.name))
		r := <-done
		if r.err != nil || r.packet.ID != server.IDConfigFinish || len(r.packet.Data) != 0 {
			t.Fatalf("%s expected empty Finish after return request: packet %#x %x error=%v", mode, r.packet.ID, r.packet.Data, r.err)
		}
		t.Logf("%s received empty Finish Configuration", mode)
		appearanceWrite(t, actor, server.IDConfigFinishAck, nil)
		p, err := actor.pr.ReadPacket()
		if err != nil {
			t.Fatalf("%s first Play read after Finish ACK: %v", mode, err)
		}
		if row.disconnect {
			if p.ID != server.IDPlayDisconnect {
				t.Fatalf("%s first Play packet %#x, want Disconnect", mode, p.ID)
			}
			checkHeldWhitelistDisconnect(t, actor, p, false)
			t.Logf("%s Finish ACK outcome first Play Disconnect %s followed by closure", mode, heldWhitelistReason)
			checkReentryStatus(t, addr, mode+" after denial", opStatus)
		} else {
			if p.ID != server.IDPlayJoinGame {
				t.Fatalf("%s first Play packet %#x, want Join Game", mode, p.ID)
			}
			id, err := protocol.NewPacketReader(p.Data).Int()
			if err != nil || id <= 0 {
				t.Fatalf("%s invalid Join Game body %x error=%v", mode, p.Data, err)
			}
			visibilityPing(t, actor, 9301, nil)
			t.Logf("%s Finish ACK outcome first Play Join Game id=%d and matching Pong", mode, id)
			checkReentryStatus(t, addr, mode+" after return", opStatus, actorStatus)
		}
		_ = actor.conn.Close()
		visibilityPing(t, op, 9302, nil)
		checkReentryStatus(t, addr, mode+" after actor cleanup", opStatus)
	}

	conn, pr, pw := loginStart(t, addr, heldWhitelistActor)
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	p, err := pr.ReadPacket()
	if err != nil || p.ID != server.IDLoginDisconnect {
		t.Fatalf("removed actor fresh Login first packet %#x %x error=%v, want Login Disconnect", p.ID, p.Data, err)
	}
	checkHeldWhitelistDisconnect(t, playSession{conn: conn, pr: pr, pw: pw}, p, true)
	t.Logf("removed actor fresh Login first Disconnect %s followed by closure", heldWhitelistReason)
	checkReentryStatus(t, addr, "fresh removed actor denied, spare capacity remains", opStatus)
}

func checkHeldWhitelistDisconnect(t *testing.T, actor playSession, p protocol.Packet, login bool) {
	t.Helper()
	var root any
	var err error
	if login {
		r := protocol.NewPacketReader(p.Data)
		var contents string
		contents, err = r.String()
		if err != nil || r.Remaining() != 0 {
			t.Fatalf("invalid whitelist Login Disconnect body %x: %v", p.Data, err)
		}
		err = json.Unmarshal([]byte(contents), &root)
	} else {
		r := bytes.NewReader(p.Data)
		root, err = nbt.ReadUnnamed(r)
		if err != nil || r.Len() != 0 {
			t.Fatalf("invalid whitelist Play Disconnect body %x: %v", p.Data, err)
		}
	}
	component, _ := root.(map[string]any)
	if err != nil || component["translate"] != heldWhitelistReason {
		t.Fatalf("whitelist Disconnect body %x decoded as %#v, error=%v", p.Data, root, err)
	}
	next, err := actor.pr.ReadPacket()
	if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("whitelist Disconnect closure next packet %#x error=%v", next.ID, err)
	}
}
