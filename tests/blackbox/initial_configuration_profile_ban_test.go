//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"syscall"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const (
	lateBanOperator      = "ProfileBanOp"
	lateBanFree          = "LateBanFree"
	lateBanFull          = "LateBanFull"
	lateBanWatcher       = "AllowedBanWatch"
	lateBanCustom        = "Initial profile decision"
	lateBanDefaultReason = "multiplayer.disconnect.banned.reason.default"
)

func TestInitialConfigurationProfileBanParity(t *testing.T) {
	var whitelist, cache []map[string]string
	for _, name := range []string{lateBanOperator, lateBanFree, lateBanFull, lateBanWatcher} {
		id := server.DashUUID(offlineUUIDBlackbox(name))
		whitelist = append(whitelist, map[string]string{"name": name, "uuid": id})
		cache = append(cache, map[string]string{"name": name, "uuid": id, "expiresOn": "2099-01-01 00:00:00 +0000"})
	}
	entries, err := json.Marshal(whitelist)
	if err != nil {
		t.Fatal(err)
	}
	userCache, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"ops.json": opsJSONFor(lateBanOperator), "whitelist.json": string(entries), "usercache.json": string(userCache),
	}
	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		dir := t.TempDir()
		addr, _, _ := vanillaConsole(t, jar, port, map[string]string{
			"max-players": "2", "view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
		}, files, dir)
		checkInitialConfigurationProfileBans(t, addr, dir)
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
		checkInitialConfigurationProfileBans(t, addr, dir)
	})
}

func checkInitialConfigurationProfileBans(t *testing.T, addr, dir string) {
	t.Helper()
	op, outcome := capacityLogin(t, addr, lateBanOperator, "profile ban operator")
	if outcome != "Play" {
		t.Fatalf("operator outcome = %s, want Play", outcome)
	}
	checkAdminCommandReply(t, op, "whitelist on", "commands.whitelist.enabled")
	opRow := offlineStatusSample(lateBanOperator)
	freeRow := offlineStatusSample(lateBanFree)
	free := withholdInitialConfigurationFinish(t, addr, lateBanFree)
	freeResult := readPendingBanFrame(free)
	checkAdminCommandReply(t, op, "ban "+lateBanFree+" "+lateBanCustom, "commands.ban.success", lateBanFree, lateBanCustom)
	visibilityPing(t, op, 8310, nil)
	checkReentryStatus(t, addr, "custom-reason ban while a slot is available", opRow)
	checkProfileBanFinish(t, free, freeResult, "custom-reason ban", nbt.List{Elem: nbt.TagString, Items: []any{lateBanCustom}})
	_ = free.conn.Close()
	checkReentryStatus(t, addr, "spare-slot connection retired", opRow)

	full := withholdInitialConfigurationFinish(t, addr, lateBanFull)
	watcher, outcome := capacityLogin(t, addr, lateBanWatcher, "permitted watcher fills final slot")
	if outcome != "Play" {
		t.Fatalf("watcher outcome = %s, want Play", outcome)
	}
	watchRow := offlineStatusSample(lateBanWatcher)
	fullResult := readPendingBanFrame(full)
	checkAdminCommandReply(t, op, "whitelist remove "+lateBanFull, "commands.whitelist.remove.success", lateBanFull)
	checkAdminCommandReply(t, op, "ban "+lateBanFull, "commands.ban.success", lateBanFull, lateBanDefaultReason)
	visibilityPing(t, op, 8311, nil)
	visibilityPing(t, watcher, 8312, nil)
	checkReentryStatus(t, addr, "banned and removed from whitelist with both slots occupied", opRow, watchRow)
	checkProfileBanFinish(t, full, fullResult, "default-reason ban at capacity", nbt.List{
		Elem: nbt.TagCompound, Items: []any{map[string]any{"translate": lateBanDefaultReason}},
	})
	_ = full.conn.Close()
	checkProfileBanRecords(t, dir, map[statusSampleJSON]string{
		freeRow: strconv.Quote(lateBanCustom), offlineStatusSample(lateBanFull): "",
	})
	visibilityPing(t, watcher, 8313, nil)
	_ = watcher.conn.Close()
	checkReentryStatus(t, addr, "watcher retired", opRow)

	checkAdminCommandReply(t, op, "pardon "+lateBanFree, "commands.pardon.success", lateBanFree)
	recovered, outcome := capacityLogin(t, addr, lateBanFree, "same pardoned profile returns")
	if outcome != "Play" {
		t.Fatalf("pardoned profile outcome = %s, want Play", outcome)
	}
	visibilityPing(t, recovered, 8314, nil)
	visibilityPing(t, op, 8315, nil)
	checkReentryStatus(t, addr, "pardoned profile and operator admitted", opRow, freeRow)
	_ = recovered.conn.Close()
	_ = op.conn.Close()
	closed := waitForStatusVisibility(t, addr, func(status statusVisibilityFields) bool { return status.Players.Online == 0 })
	if closed.Players.Online != 0 || closed.Players.Max != 2 {
		t.Fatalf("terminal Status = %d/%d, want 0/2", closed.Players.Online, closed.Players.Max)
	}
	t.Log("terminal Status 0/2")
}

type pendingBanFrame struct {
	packet protocol.Packet
	err    error
}

func readPendingBanFrame(peer playSession) <-chan pendingBanFrame {
	result := make(chan pendingBanFrame, 1)
	go func() {
		packet, err := peer.pr.ReadPacket()
		result <- pendingBanFrame{packet, err}
	}()
	return result
}

func checkProfileBanFinish(t *testing.T, peer playSession, result <-chan pendingBanFrame, phase string, wantArgs nbt.List) {
	t.Helper()
	select {
	case frame := <-result:
		t.Fatalf("%s received a frame before Finish acknowledgment: packet %#x, error %v", phase, frame.packet.ID, frame.err)
	default:
	}
	appearanceWrite(t, peer, server.IDConfigFinishAck, nil)
	frame := <-result
	if frame.err != nil || frame.packet.ID != server.IDPlayDisconnect {
		t.Fatalf("%s first packet after Finish acknowledgment = %#x, error %v, want Play Disconnect", phase, frame.packet.ID, frame.err)
	}
	r := bytes.NewReader(frame.packet.Data)
	reason, err := nbt.ReadUnnamed(r)
	want := map[string]any{"translate": "multiplayer.disconnect.banned.reason", "with": wantArgs}
	if err != nil || r.Len() != 0 || !reflect.DeepEqual(reason, want) {
		t.Fatalf("%s first Play Disconnect = %#v, error %v, want %#v", phase, reason, err, want)
	}
	next, err := peer.pr.ReadPacket()
	if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("%s disconnect did not close: next packet %#x, error %v", phase, next.ID, err)
	}
	t.Logf("%s first packet after Finish acknowledgment %#x %#v followed by closure", phase, frame.packet.ID, reason)
}

func checkProfileBanRecords(t *testing.T, dir string, want map[statusSampleJSON]string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "banned-players.json"))
	if err != nil {
		t.Fatal(err)
	}
	var records []struct {
		Name   string          `json:"name"`
		UUID   string          `json:"uuid"`
		Reason json.RawMessage `json:"reason"`
	}
	if err := json.Unmarshal(b, &records); err != nil {
		t.Fatal(err)
	}
	got := make(map[statusSampleJSON]string, len(records))
	for _, entry := range records {
		got[statusSampleJSON{Name: entry.Name, ID: entry.UUID}] = string(entry.Reason)
		t.Logf("persisted profile ban %s %s, raw reason JSON %q", entry.Name, entry.UUID, string(entry.Reason))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("persisted profile bans = %v, want %v", got, want)
	}
}
