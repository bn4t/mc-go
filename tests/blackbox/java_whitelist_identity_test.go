//go:build blackbox

package blackbox

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const whitelistIdentitySeed = `[{"uuid":"a59a20c2-92b9-38ec-9dd0-e0f35ef9e52d","name":"WhiteSeedOp"},{"uuid":"98be3834-a82a-3bda-af82-b32dc85db83c","name":"PriorWhiteName"},{"uuid":"31d857f5-a931-3f22-b58a-0e0f195a639c","name":"WhiteNameOnly"},{"uuid":"233d505c-7c31-3d33-8d4f-b21d83daee77","name":"WhiteExact"}]` + "\n"

const whitelistIdentityOperators = `[{"uuid":"a59a20c2-92b9-38ec-9dd0-e0f35ef9e52d","name":"WhiteSeedOp","level":4,"bypassesPlayerLimit":false},{"uuid":"a58bd1dd-266c-34c3-892c-fdd64fa8fdaf","name":"PriorOpName","level":4,"bypassesPlayerLimit":false}]` + "\n"

func TestJavaWhitelistIdentityParity(t *testing.T) {
	files := map[string]string{"ops.json": whitelistIdentityOperators, "whitelist.json": whitelistIdentitySeed}
	runJavaWhitelistFixture(t, files, checkWhitelistIdentity)
}

func TestJavaWhitelistCapacityOrderParity(t *testing.T) {
	const bypassOperator = "WhiteBypass"
	var ops []playerLimitOperator
	if err := json.Unmarshal([]byte(whitelistIdentityOperators), &ops); err != nil {
		t.Fatal(err)
	}
	ops = append(ops, playerLimitOperator{
		Name: bypassOperator, UUID: server.DashUUID(offlineUUIDBlackbox(bypassOperator)), Level: 4, BypassesPlayerLimit: true,
	})
	data, err := json.Marshal(ops)
	if err != nil {
		t.Fatal(err)
	}
	cache, err := json.Marshal([]map[string]string{{
		"name": "WhiteUUIDOnly", "uuid": server.DashUUID(offlineUUIDBlackbox("WhiteUUIDOnly")), "expiresOn": "2099-01-01 00:00:00 +0000",
	}})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"ops.json": string(data), "whitelist.json": whitelistIdentitySeed, "usercache.json": string(cache)}
	runJavaWhitelistFixture(t, files, func(t *testing.T, addr, dir string) {
		op := loginWhitelistOperator(t, addr)
		holder := checkWhitelistIdentityLogin(t, addr, "WhiteExact", "matching profile fills last slot", "")
		opRow, holderRow := offlineStatusSample("WhiteSeedOp"), offlineStatusSample("WhiteExact")
		checkReentryStatus(t, addr, "both Play slots occupied", opRow, holderRow)
		if status := fetchStatus(t, addr); status.Players.Online != 2 || status.Players.Max != 2 {
			t.Fatalf("capacity Status = %d/%d, want 2/2", status.Players.Online, status.Players.Max)
		}
		for _, tc := range []struct{ name, phase, wantReason string }{
			{"WhiteUUIDOnly", "matching UUID at capacity", "multiplayer.disconnect.server_full"},
			{"WhiteNameOnly", "different UUID at capacity", "multiplayer.disconnect.not_whitelisted"},
			{"WhiteExempt", "operator without capacity exception", "multiplayer.disconnect.server_full"},
			{bypassOperator, "operator with capacity exception", ""},
		} {
			peer := checkWhitelistIdentityLogin(t, addr, tc.name, tc.phase, tc.wantReason)
			if tc.wantReason == "" {
				visibilityPing(t, peer, 8530, nil)
				checkReentryStatus(t, addr, "flagged operator joins above limit", opRow, holderRow, offlineStatusSample(tc.name))
			}
			_ = peer.conn.Close()
			visibilityPing(t, op, 8531, nil)
			visibilityPing(t, holder, 8532, nil)
			checkReentryStatus(t, addr, "both existing players after "+tc.phase, opRow, holderRow)
		}
		const banReason = "Capacity check"
		checkAdminCommandReply(t, op, "ban WhiteUUIDOnly "+banReason, "commands.ban.success", "WhiteUUIDOnly", banReason)
		banned := checkWhitelistIdentityLogin(t, addr, "WhiteUUIDOnly", "banned matching UUID at capacity", "multiplayer.disconnect.banned.reason", banReason)
		_ = banned.conn.Close()
		visibilityPing(t, op, 8533, nil)
		visibilityPing(t, holder, 8534, nil)
		checkReentryStatus(t, addr, "both existing players after the profile ban refusal", opRow, holderRow)
		_ = holder.conn.Close()
		_ = op.conn.Close()
		checkWhitelistFixtureCleanup(t, addr, dir)
	})
}

func runJavaWhitelistFixture(t *testing.T, files map[string]string, check func(*testing.T, string, string)) {
	t.Helper()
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
		check(t, addr, dir)
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		dir := t.TempDir()
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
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
		check(t, addr, dir)
	})
}

func loginWhitelistOperator(t *testing.T, addr string) playSession {
	t.Helper()
	const operator = "WhiteSeedOp"
	op, outcome := capacityLogin(t, addr, operator, "whitelist operator")
	if outcome != "Play" {
		t.Fatalf("operator outcome = %s, want Play", outcome)
	}
	checkAdminCommandReply(t, op, "whitelist on", "commands.whitelist.enabled")
	return op
}

func checkWhitelistIdentity(t *testing.T, addr, dir string) {
	t.Helper()
	op := loginWhitelistOperator(t, addr)
	opRow := offlineStatusSample("WhiteSeedOp")
	for _, tc := range []struct{ name, phase, wantReason string }{
		{"WhiteUUIDOnly", "matching UUID with stale stored name", ""},
		{"WhiteNameOnly", "matching name with a different stored UUID", "multiplayer.disconnect.not_whitelisted"},
		{"WhiteExact", "exact ordinary profile", ""},
		{"WhiteExempt", "matching operator UUID without a whitelist entry", ""},
	} {
		peer := checkWhitelistIdentityLogin(t, addr, tc.name, tc.phase, tc.wantReason)
		if tc.wantReason == "" {
			visibilityPing(t, peer, 8520, nil)
			checkReentryStatus(t, addr, tc.phase, opRow, offlineStatusSample(tc.name))
		}
		_ = peer.conn.Close()
		visibilityPing(t, op, 8521, nil)
		checkReentryStatus(t, addr, "operator only after "+tc.phase, opRow)
	}
	_ = op.conn.Close()
	checkWhitelistFixtureCleanup(t, addr, dir)
}

func checkWhitelistFixtureCleanup(t *testing.T, addr, dir string) {
	t.Helper()
	stored, err := os.ReadFile(filepath.Join(dir, "whitelist.json"))
	if err != nil || string(stored) != whitelistIdentitySeed {
		t.Fatalf("seeded whitelist was changed: %s, %v", stored, err)
	}
	t.Log("seeded whitelist.json retained byte for byte")
	closed := waitForStatusVisibility(t, addr, func(status statusVisibilityFields) bool { return status.Players.Online == 0 })
	if closed.Players.Online != 0 || closed.Players.Max != 2 {
		t.Fatalf("terminal Status = %d/%d, want 0/2", closed.Players.Online, closed.Players.Max)
	}
}

func checkWhitelistIdentityLogin(t *testing.T, addr, name, phase, wantReason string, wantArgs ...any) playSession {
	t.Helper()
	conn, reader, writer := loginStart(t, addr, name)
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
		t.Fatal(err)
	}
	peer := playSession{conn: conn, pr: reader, pw: writer}
	packet, err := reader.ReadPacket()
	if err != nil {
		t.Fatalf("%s first Login packet: %v", phase, err)
	}
	if wantReason != "" {
		if packet.ID != server.IDLoginDisconnect {
			t.Fatalf("%s first Login packet %#x, want Disconnect", phase, packet.ID)
		}
		r := protocol.NewPacketReader(packet.Data)
		body, err := r.String()
		var root map[string]any
		want := map[string]any{"translate": wantReason}
		if len(wantArgs) != 0 {
			want["with"] = wantArgs
		}
		if err != nil || r.Remaining() != 0 || json.Unmarshal([]byte(body), &root) != nil || !reflect.DeepEqual(root, want) {
			t.Fatalf("%s Login Disconnect = %s, error %v, want %#v", phase, body, err, want)
		}
		next, err := reader.ReadPacket()
		if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
			t.Fatalf("%s Login Disconnect did not close: next packet %#x, error %v", phase, next.ID, err)
		}
		t.Logf("%s first Login packet %#x %s then closure", phase, packet.ID, body)
		return peer
	}
	if packet.ID != server.IDLoginSuccess {
		t.Fatalf("%s first Login packet %#x, want Login Success", phase, packet.ID)
	}
	r := protocol.NewPacketReader(packet.Data)
	uuid, uuidErr := r.UUID()
	gotName, nameErr := r.String()
	properties, propertiesErr := r.VarInt()
	_, sessionErr := r.UUID()
	if uuidErr != nil || nameErr != nil || propertiesErr != nil || sessionErr != nil ||
		uuid != offlineUUIDBlackbox(name) || name != gotName || properties != 0 || r.Remaining() != 0 {
		t.Fatalf("%s invalid offline Login Success body %x", phase, packet.Data)
	}
	t.Logf("%s Login Success %s %s", phase, gotName, server.DashUUID(uuid))
	appearanceWrite(t, peer, server.IDLoginAcknowledged, nil)
	appearanceWrite(t, peer, server.IDConfigClientInformation, appearanceSettings(0x7f, 1))
	finish, err := readCapacityConfiguration(peer, true, nil)
	if err != nil || finish.ID != server.IDConfigFinish || len(finish.Data) != 0 {
		t.Fatalf("%s Configuration packet %#x body %x error %v, want empty Finish", phase, finish.ID, finish.Data, err)
	}
	appearanceWrite(t, peer, server.IDConfigFinishAck, nil)
	if readCapacityPlay(t, peer, phase) == 0 {
		t.Fatalf("%s failed final Play admission", phase)
	}
	return peer
}
