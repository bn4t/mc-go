//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const expiryProfiles = `[{"name":"ExpiryProfOld","created":"2000-01-01 00:00:00 +0000","expires":"2001-01-01 00:00:00 +0000","source":"ExpiryFixture","reason":"Local expiry check","uuid":"5e8e9f81-9789-3756-80e0-a4ed66db96ad"},{"name":"ExpiryProfLive","created":"2000-01-01 00:00:00 +0000","expires":"forever","source":"ExpiryFixture","reason":"Local expiry check","uuid":"8d9dbf5c-d3e5-378c-93df-e6a2922a67a4"}]` + "\n"
const expiryAddresses = `[{"ip":"127.0.0.2","created":"2000-01-01 00:00:00 +0000","expires":"2001-01-01 00:00:00 +0000","source":"ExpiryFixture","reason":"Local expiry check"},{"ip":"127.0.0.3","created":"2000-01-01 00:00:00 +0000","expires":"forever","source":"ExpiryFixture","reason":"Local expiry check"}]` + "\n"

func TestJavaLoginBanExpiryParity(t *testing.T) {
	files := map[string]string{"banned-players.json": expiryProfiles, "banned-ips.json": expiryAddresses}
	t.Run("official", func(t *testing.T) {
		jar := blackboxJar(t)
		dir := t.TempDir()
		addr, console, wait := vanillaConsole(t, jar, expiryPort(t), map[string]string{
			"server-ip": "127.0.0.1", "white-list": "false", "max-players": "2",
			"view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
		}, files, dir)
		initial := readExpiryFiles(t, dir)
		checkExpiryLogins(t, addr, false)
		console("stop")
		if code := wait(); code != 0 {
			t.Fatalf("Java stop code %d", code)
		}
		checkExpiryFiles(t, dir, initial)
	})
	for _, run := range []struct {
		name         string
		expiredFirst bool
	}{{"go", false}, {"go expired first", true}} {
		t.Run(run.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, data := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			addr := startMcGoCfg(t, expiryPort(t), func(s *server.Server) {
				s.ServerDir = dir
				s.MaxPlayers, s.ViewDistance, s.SimulationDistance = 2, 2, 2
				s.NetworkCompressionThreshold = -1
				if err := s.LoadAdminFiles(); err != nil {
					t.Fatal(err)
				}
			})
			initial := readExpiryFiles(t, dir)
			checkExpiryLogins(t, addr, run.expiredFirst)
			checkExpiryFiles(t, dir, initial)
		})
	}
}

func expiryPort(t *testing.T) int {
	t.Helper()
	port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	return port
}

func readExpiryFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := make(map[string][]byte, 2)
	for _, name := range []string{"banned-players.json", "banned-ips.json"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = data
	}
	return files
}

func checkExpiryFiles(t *testing.T, dir string, initial map[string][]byte) {
	t.Helper()
	current := readExpiryFiles(t, dir)
	for name, want := range initial {
		if !bytes.Equal(current[name], want) {
			t.Errorf("ban lookups changed the persisted %s", name)
		}
	}
}

func checkExpiryLogins(t *testing.T, addr string, expiredFirst bool) {
	t.Helper()
	type loginCase struct {
		name, source, reason string
		refuse               bool
	}
	for _, pair := range [][2]loginCase{
		{
			{"ExpiryProfLive", "127.0.0.1", "multiplayer.disconnect.banned.reason", true},
			{"ExpiryProfOld", "127.0.0.1", "", false},
		},
		{
			{"ExpiryAddrLive", "127.0.0.3", "multiplayer.disconnect.banned_ip.reason", true},
			{"ExpiryAddrOld", "127.0.0.2", "", false},
		},
	} {
		if expiredFirst {
			pair[0], pair[1] = pair[1], pair[0]
		}
		for _, row := range pair {
			checkEmptyExpiryStatus(t, addr)
			checkExpiryLogin(t, addr, row.name, row.source, row.reason, row.refuse)
		}
	}
	checkEmptyExpiryStatus(t, addr)
}

func checkEmptyExpiryStatus(t *testing.T, addr string) {
	t.Helper()
	status := waitForStatusVisibility(t, addr, func(status statusVisibilityFields) bool { return status.Players.Online == 0 })
	if status.Players.Online != 0 || status.Players.Max != 2 {
		t.Fatalf("Status %d/%d, want 0/2", status.Players.Online, status.Players.Max)
	}
}

func checkExpiryLogin(t *testing.T, addr, name, source, translation string, expectRefusal bool) {
	t.Helper()
	ip := net.ParseIP(source)
	dialer := net.Dialer{Timeout: 10 * time.Second, LocalAddr: &net.TCPAddr{IP: ip}}
	conn, err := dialer.Dial("tcp4", addr)
	if err != nil {
		t.Fatalf("%s dial from %s: %v", name, source, err)
	}
	defer conn.Close()
	if local, ok := conn.LocalAddr().(*net.TCPAddr); !ok || !local.IP.Equal(ip) {
		t.Fatalf("%s local socket = %v, want %s", name, conn.LocalAddr(), source)
	}
	if err := conn.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
		t.Fatal(err)
	}
	reader, writer := protocol.NewReader(conn), protocol.NewWriter(conn)
	if err := handshake(writer, server.NextLogin); err != nil {
		t.Fatal(err)
	}
	var login protocol.Buffer
	login.String(name)
	login.UUID(offlineUUIDBlackbox(name))
	if err := writer.WritePacket(server.IDLoginStart, login.Bytes()); err != nil {
		t.Fatal(err)
	}
	packet, err := reader.ReadPacket()
	if err != nil {
		t.Fatalf("%s first Login packet: %v", name, err)
	}
	r := protocol.NewPacketReader(packet.Data)
	if packet.ID == server.IDLoginDisconnect {
		if !expectRefusal {
			t.Fatalf("%s received a Login Disconnect for an expired ban: %x", name, packet.Data)
		}
		body, err := r.String()
		var component struct {
			Translate string            `json:"translate"`
			With      []json.RawMessage `json:"with"`
		}
		if err != nil || r.Remaining() != 0 || json.Unmarshal([]byte(body), &component) != nil || component.Translate != translation || len(component.With) != 1 {
			t.Fatalf("%s invalid Login Disconnect %s: %v", name, body, err)
		}
		var reason string
		if err := json.Unmarshal(component.With[0], &reason); err != nil {
			var text struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(component.With[0], &text); err != nil {
				t.Fatal(err)
			}
			reason = text.Text
		}
		if reason != "Local expiry check" {
			t.Fatalf("%s reason = %q", name, reason)
		}
		next, err := reader.ReadPacket()
		if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
			t.Fatalf("%s Login Disconnect did not close: packet %#x error %v", name, next.ID, err)
		}
		t.Logf("%s from %s first Login packet %#x %s then closure (%v)", name, source, packet.ID, body, err)
		return
	}
	if expectRefusal || packet.ID != server.IDLoginSuccess {
		t.Fatalf("%s unexpected first Login packet %#x", name, packet.ID)
	}
	uuid, uuidErr := r.UUID()
	gotName, nameErr := r.String()
	properties, propertiesErr := r.VarInt()
	_, sessionErr := r.UUID()
	if uuidErr != nil || nameErr != nil || propertiesErr != nil || sessionErr != nil ||
		uuid != offlineUUIDBlackbox(name) || gotName != name || properties != 0 || r.Remaining() != 0 {
		t.Fatalf("%s invalid Login Success %x", name, packet.Data)
	}
	t.Logf("%s from %s received Login Success %s", name, source, server.DashUUID(uuid))
	peer := playSession{conn: conn, pr: reader, pw: writer}
	appearanceWrite(t, peer, server.IDLoginAcknowledged, nil)
	appearanceWrite(t, peer, server.IDConfigClientInformation, appearanceSettings(0x7f, 1))
	finish, err := readCapacityConfiguration(peer, true, nil)
	if err != nil || finish.ID != server.IDConfigFinish {
		t.Fatalf("%s Configuration Finish = %#x, %v", name, finish.ID, err)
	}
	appearanceWrite(t, peer, server.IDConfigFinishAck, nil)
	if readCapacityPlay(t, peer, name) == 0 {
		t.Fatalf("%s missing Join Game", name)
	}
	visibilityPing(t, peer, 8670, nil)
	checkReentryStatus(t, addr, name+" Play Pong", offlineStatusSample(name))
}
