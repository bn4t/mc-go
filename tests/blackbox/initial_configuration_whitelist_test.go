//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const (
	lateWhitelistOperator = "WhiteListOp"
	lateWhitelistFree     = "LateWhiteFree"
	lateWhitelistFull     = "LateWhiteFull"
	lateWhitelistWatcher  = "WhiteSlotWatch"
	lateWhitelistExempt   = "LateWhiteOp"
)

func TestInitialConfigurationWhitelistParity(t *testing.T) {
	whitelist := []statusSampleJSON{
		offlineStatusSample(lateWhitelistOperator), offlineStatusSample(lateWhitelistFree),
		offlineStatusSample(lateWhitelistFull), offlineStatusSample(lateWhitelistWatcher),
		offlineStatusSample(lateWhitelistExempt),
	}
	var entries, cache []map[string]string
	for _, profile := range whitelist {
		entries = append(entries, map[string]string{"uuid": profile.ID, "name": profile.Name})
		cache = append(cache, map[string]string{"uuid": profile.ID, "name": profile.Name, "expiresOn": "2099-01-01 00:00:00 +0000"})
	}
	blob, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	userCache, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	ops, err := json.Marshal([]playerLimitOperator{
		{Name: lateWhitelistOperator, UUID: offlineStatusSample(lateWhitelistOperator).ID, Level: 4},
		{Name: lateWhitelistExempt, UUID: offlineStatusSample(lateWhitelistExempt).ID, Level: 4},
		// A configured name with a different UUID must still receive the whitelist denial.
		{Name: lateWhitelistFull, UUID: offlineStatusSample("OtherOperator").ID, Level: 4},
	})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"ops.json": string(ops), "whitelist.json": string(blob),
		// The local profiles keep administrative command lookup self-contained.
		"usercache.json": string(userCache),
	}
	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		addr, _, _ := vanillaConsole(t, jar, port, map[string]string{
			"max-players": "2", "view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
		}, files, "")
		checkInitialConfigurationWhitelist(t, addr)
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		dir := t.TempDir()
		for name, contents := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			s.ServerDir, s.OpsRequired = dir, true
			s.MaxPlayers, s.ViewDistance, s.SimulationDistance = 2, 2, 2
			s.NetworkCompressionThreshold = -1
			if err := s.LoadAdminFiles(); err != nil {
				t.Fatal(err)
			}
		})
		checkInitialConfigurationWhitelist(t, addr)
	})
}

func offlineStatusSample(name string) statusSampleJSON {
	return statusSampleJSON{Name: name, ID: server.DashUUID(offlineUUIDBlackbox(name))}
}

func checkInitialConfigurationWhitelist(t *testing.T, addr string) {
	t.Helper()
	op, outcome := capacityLogin(t, addr, lateWhitelistOperator, "whitelist operator")
	if outcome != "Play" {
		t.Fatalf("operator outcome = %s, want Play", outcome)
	}
	checkAdminCommandReply(t, op, "whitelist on", "commands.whitelist.enabled")
	operatorRow := offlineStatusSample(lateWhitelistOperator)
	checkReentryStatus(t, addr, "operator admitted with spare capacity", operatorRow)

	free := withholdInitialConfigurationFinish(t, addr, lateWhitelistFree)
	checkReentryStatus(t, addr, "first identity pending with spare capacity", operatorRow)
	checkAdminCommandReply(t, op, "whitelist remove "+lateWhitelistFree, "commands.whitelist.remove.success", lateWhitelistFree)
	checkInitialWhitelistFinish(t, free, "spare-capacity client", server.IDPlayDisconnect)
	_ = free.conn.Close()
	visibilityPing(t, op, 8101, nil)
	checkReentryStatus(t, addr, "first actor retired", operatorRow)

	full := withholdInitialConfigurationFinish(t, addr, lateWhitelistFull)
	watcher, outcome := capacityLogin(t, addr, lateWhitelistWatcher, "allowed watcher fills final slot")
	if outcome != "Play" {
		t.Fatalf("watcher outcome = %s, want Play", outcome)
	}
	watcherRow := offlineStatusSample(lateWhitelistWatcher)
	checkReentryStatus(t, addr, "operator and permitted watcher fill capacity", operatorRow, watcherRow)
	checkAdminCommandReply(t, op, "whitelist remove "+lateWhitelistFull, "commands.whitelist.remove.success", lateWhitelistFull)
	checkInitialWhitelistFinish(t, full, "full-capacity client", server.IDPlayDisconnect)
	_ = full.conn.Close()
	visibilityPing(t, op, 8102, nil)
	visibilityPing(t, watcher, 8103, nil)
	checkReentryStatus(t, addr, "operator and watcher remain admitted", operatorRow, watcherRow)
	_ = watcher.conn.Close()
	checkReentryStatus(t, addr, "operator with room for an exempt profile", operatorRow)

	exempt := withholdInitialConfigurationFinish(t, addr, lateWhitelistExempt)
	checkAdminCommandReply(t, op, "whitelist remove "+lateWhitelistExempt, "commands.whitelist.remove.success", lateWhitelistExempt)
	checkInitialWhitelistFinish(t, exempt, "configured operator client", server.IDPlayJoinGame)
	checkReentryStatus(t, addr, "both configured operators remain admitted", operatorRow, offlineStatusSample(lateWhitelistExempt))
	_ = exempt.conn.Close()
	_ = op.conn.Close()
	closed := waitForStatusVisibility(t, addr, func(status statusVisibilityFields) bool { return status.Players.Online == 0 })
	if closed.Players.Online != 0 || closed.Players.Max != 2 {
		t.Fatalf("terminal Status = %d/%d, want 0/2", closed.Players.Online, closed.Players.Max)
	}
	t.Log("terminal Status 0/2")
}

func checkAdminCommandReply(t *testing.T, op playSession, command, reason string, wantArgs ...string) {
	t.Helper()
	sendCommand(t, op.pw, command)
	appearanceReadUntil(t, op, func(p protocol.Packet) bool {
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		r := bytes.NewReader(p.Data)
		root, err := nbt.ReadUnnamed(r)
		component, _ := root.(map[string]any)
		if err != nil || component["translate"] != reason {
			return false
		}
		overlay, err := r.ReadByte()
		if err != nil || overlay != 0 || r.Len() != 0 {
			t.Fatalf("%s invalid System Chat body %x", command, p.Data)
		}
		args := nbtArgs(component)
		if len(args) != len(wantArgs) {
			t.Fatalf("%s translated arguments = %#v, want %q", command, args, wantArgs)
		}
		for i, want := range wantArgs {
			if componentPlain(unwrapComponentArgument(args[i])) != want {
				t.Fatalf("%s translated argument %d = %#v, want %q", command, i, args[i], want)
			}
		}
		t.Logf("operator command %q received %s %v", command, reason, args)
		return true
	})
}

func withholdInitialConfigurationFinish(t *testing.T, addr, name string) playSession {
	t.Helper()
	conn, reader, writer := loginStart(t, addr, name)
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(90 * time.Second)); err != nil {
		t.Fatal(err)
	}
	peer := playSession{conn: conn, pr: reader, pw: writer}
	uuid, gotName := readLoginSuccess(t, reader, writer, name)
	if gotName != name || uuid != offlineUUIDBlackbox(name) {
		t.Fatalf("pending Login identity = %s %x, want %s", gotName, uuid, name)
	}
	appearanceWrite(t, peer, server.IDLoginAcknowledged, nil)
	appearanceWrite(t, peer, server.IDConfigClientInformation, appearanceSettings(0x7f, 1))
	finish, err := readCapacityConfiguration(peer, true, nil)
	if err != nil || finish.ID != server.IDConfigFinish || len(finish.Data) != 0 {
		t.Fatalf("pending Configuration packet %#x %x, error %v, want empty Finish", finish.ID, finish.Data, err)
	}
	t.Logf("%s %s received Login Success and empty Finish Configuration, acknowledgment withheld", name, server.DashUUID(uuid))
	return peer
}

func checkInitialWhitelistFinish(t *testing.T, peer playSession, phase string, want int32) {
	t.Helper()
	appearanceWrite(t, peer, server.IDConfigFinishAck, nil)
	packet, err := peer.pr.ReadPacket()
	if err != nil || packet.ID != want {
		t.Fatalf("%s first Play packet after Finish acknowledgment = %#x, error %v, want %#x", phase, packet.ID, err, want)
	}
	switch packet.ID {
	case server.IDPlayDisconnect:
		r := bytes.NewReader(packet.Data)
		root, err := nbt.ReadUnnamed(r)
		component, _ := root.(map[string]any)
		reason := component["translate"]
		if err != nil || r.Len() != 0 || reason != "multiplayer.disconnect.not_whitelisted" {
			t.Fatalf("%s invalid Play Disconnect %x: %#v %v", phase, packet.Data, root, err)
		}
		next, err := peer.pr.ReadPacket()
		if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
			t.Fatalf("%s disconnect did not close: next packet %#x, error %v", phase, next.ID, err)
		}
		t.Logf("%s first Play packet %#x %s followed by closure", phase, packet.ID, reason)
	case server.IDPlayJoinGame:
		id, err := protocol.NewPacketReader(packet.Data).Int()
		if err != nil || id <= 0 {
			t.Fatalf("%s invalid Join Game body %x, error %v", phase, packet.Data, err)
		}
		visibilityPing(t, peer, 8100, nil)
		t.Logf("%s first Play packet %#x Join Game entity %d and Play Pong", phase, packet.ID, id)
	}
}
