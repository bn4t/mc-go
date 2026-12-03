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

const whitelistIdentitySeed = `[{"uuid":"a59a20c2-92b9-38ec-9dd0-e0f35ef9e52d","name":"WhiteSeedOp"},{"uuid":"98be3834-a82a-3bda-af82-b32dc85db83c","name":"PriorWhiteName"},{"uuid":"31d857f5-a931-3f22-b58a-0e0f195a639c","name":"WhiteNameOnly"},{"uuid":"233d505c-7c31-3d33-8d4f-b21d83daee77","name":"WhiteExact"}]` + "\n"

const whitelistIdentityOperators = `[{"uuid":"a59a20c2-92b9-38ec-9dd0-e0f35ef9e52d","name":"WhiteSeedOp","level":4,"bypassesPlayerLimit":false},{"uuid":"a58bd1dd-266c-34c3-892c-fdd64fa8fdaf","name":"PriorOpName","level":4,"bypassesPlayerLimit":false}]` + "\n"

func TestJavaWhitelistIdentityParity(t *testing.T) {
	files := map[string]string{"ops.json": whitelistIdentityOperators, "whitelist.json": whitelistIdentitySeed}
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
		checkWhitelistIdentity(t, addr, dir)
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
		checkWhitelistIdentity(t, addr, dir)
	})
}

func checkWhitelistIdentity(t *testing.T, addr, dir string) {
	t.Helper()
	const operator = "WhiteSeedOp"
	op, outcome := capacityLogin(t, addr, operator, "whitelist operator")
	if outcome != "Play" {
		t.Fatalf("operator outcome = %s, want Play", outcome)
	}
	sendCommand(t, op.pw, "whitelist on")
	appearanceReadUntil(t, op, func(p protocol.Packet) bool {
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		root, err := nbt.ReadUnnamed(bytes.NewReader(p.Data))
		component, _ := root.(map[string]any)
		return err == nil && component["translate"] == "commands.whitelist.enabled"
	})
	t.Log("operator received typed commands.whitelist.enabled")
	opRow := statusSampleJSON{Name: operator, ID: server.DashUUID(offlineUUIDBlackbox(operator))}
	for _, tc := range []struct {
		name, phase string
		wantPlay    bool
	}{
		{"WhiteUUIDOnly", "matching UUID with stale stored name", true},
		{"WhiteNameOnly", "matching name with a different stored UUID", false},
		{"WhiteExact", "exact ordinary profile", true},
		{"WhiteExempt", "matching operator UUID without a whitelist entry", true},
	} {
		peer, admitted := observeWhitelistIdentityLogin(t, addr, tc.name, tc.phase)
		if admitted != tc.wantPlay {
			t.Fatalf("%s admitted to Play = %t, want %t", tc.phase, admitted, tc.wantPlay)
		}
		if admitted {
			visibilityPing(t, peer, 8520, nil)
			row := statusSampleJSON{Name: tc.name, ID: server.DashUUID(offlineUUIDBlackbox(tc.name))}
			checkReentryStatus(t, addr, tc.phase, opRow, row)
		}
		_ = peer.conn.Close()
		visibilityPing(t, op, 8521, nil)
		checkReentryStatus(t, addr, "operator only after "+tc.phase, opRow)
	}
	stored, err := os.ReadFile(filepath.Join(dir, "whitelist.json"))
	if err != nil || string(stored) != whitelistIdentitySeed {
		t.Fatalf("seeded whitelist was changed: %s, %v", stored, err)
	}
	t.Log("seeded whitelist.json retained byte for byte")
	_ = op.conn.Close()
	closed := waitForStatusVisibility(t, addr, func(status statusVisibilityFields) bool { return status.Players.Online == 0 })
	if closed.Players.Online != 0 || closed.Players.Max != 2 {
		t.Fatalf("terminal Status = %d/%d, want 0/2", closed.Players.Online, closed.Players.Max)
	}
}

func observeWhitelistIdentityLogin(t *testing.T, addr, name, phase string) (playSession, bool) {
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
	if packet.ID == server.IDLoginDisconnect {
		r := protocol.NewPacketReader(packet.Data)
		body, err := r.String()
		var root map[string]any
		if err != nil || r.Remaining() != 0 || json.Unmarshal([]byte(body), &root) != nil || len(root) != 1 || root["translate"] != "multiplayer.disconnect.not_whitelisted" {
			t.Fatalf("%s Login Disconnect body %x: %v", phase, packet.Data, err)
		}
		next, err := reader.ReadPacket()
		if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
			t.Fatalf("%s Login Disconnect did not close: next packet %#x, error %v", phase, next.ID, err)
		}
		t.Logf("%s first Login packet %#x %s then closure", phase, packet.ID, body)
		return peer, false
	}
	if packet.ID != server.IDLoginSuccess {
		t.Fatalf("%s first Login packet %#x, want Login Success or Disconnect", phase, packet.ID)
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
	return peer, true
}
