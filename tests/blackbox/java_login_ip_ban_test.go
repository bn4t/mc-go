//go:build blackbox

package blackbox

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const ipLoginWhitelist = `[{"uuid":"9ef9e313-be0f-3a55-9cbc-8366d14decbc","name":"IPGateOp"},{"uuid":"7214f8ce-5e73-35f4-8333-690195a906d9","name":"IPListed"},{"uuid":"4f35c450-2e6f-341e-bc89-fa08fb6379ed","name":"IPSafePeer"}]` + "\n"

const ipLoginOps = `[{"uuid":"9ef9e313-be0f-3a55-9cbc-8366d14decbc","name":"IPGateOp","level":4,"bypassesPlayerLimit":false}]` + "\n"

const ipLoginBans = `[{"ip":"127.0.0.2","created":"2026-12-03 00:00:00 +0000","source":"LocalFixture","expires":"forever","reason":"Local address policy"}]` + "\n"

func TestJavaLoginIPBanOrderParity(t *testing.T) {
	files := map[string]string{"ops.json": ipLoginOps, "whitelist.json": ipLoginWhitelist, "banned-ips.json": ipLoginBans}
	runJavaWhitelistFixture(t, files, checkLoginIPBanOrder)
}

func checkLoginIPBanOrder(t *testing.T, addr, dir string) {
	t.Helper()
	operator, outcome := capacityLogin(t, addr, "IPGateOp", "operator from ordinary loopback")
	if outcome != "Play" {
		t.Fatalf("operator outcome = %s, want Play", outcome)
	}
	checkAdminCommandReply(t, operator, "whitelist on", "commands.whitelist.enabled")
	notWhitelisted := map[string]any{"translate": "multiplayer.disconnect.not_whitelisted"}
	ipBanned := map[string]any{
		"translate": "multiplayer.disconnect.banned_ip.reason",
		"with":      []any{"Local address policy"},
	}
	opRow := offlineStatusSample("IPGateOp")
	checkReentryStatus(t, addr, "spare capacity", opRow)
	if status := fetchStatus(t, addr); status.Players.Online != 1 || status.Players.Max != 2 {
		t.Fatalf("spare-capacity Status = %d/%d, want 1/2", status.Players.Online, status.Players.Max)
	}
	checkIPBanLogin(t, addr, "IPUnlisted", "unlisted IP-banned profile with spare capacity", notWhitelisted)
	checkIPBanLogin(t, addr, "IPListed", "listed IP-banned profile with spare capacity", ipBanned)
	visibilityPing(t, operator, 8650, nil)
	checkReentryStatus(t, addr, "operator remains live with spare capacity", opRow)

	holder, outcome := capacityLogin(t, addr, "IPSafePeer", "permitted peer from ordinary loopback")
	if outcome != "Play" {
		t.Fatalf("permitted peer outcome = %s, want Play", outcome)
	}
	holderRow := offlineStatusSample("IPSafePeer")
	checkReentryStatus(t, addr, "both Play slots occupied", opRow, holderRow)
	if status := fetchStatus(t, addr); status.Players.Online != 2 || status.Players.Max != 2 {
		t.Fatalf("capacity Status = %d/%d, want 2/2", status.Players.Online, status.Players.Max)
	}
	checkIPBanLogin(t, addr, "IPUnlisted", "unlisted IP-banned profile at capacity", notWhitelisted)
	checkIPBanLogin(t, addr, "IPListed", "listed IP-banned profile at capacity", ipBanned)
	visibilityPing(t, operator, 8651, nil)
	visibilityPing(t, holder, 8652, nil)
	checkReentryStatus(t, addr, "both established peers remain live", opRow, holderRow)
	whitelist, err := os.ReadFile(filepath.Join(dir, "whitelist.json"))
	if err != nil || string(whitelist) != ipLoginWhitelist {
		t.Fatalf("whitelist seed changed: %s, %v", whitelist, err)
	}
	bans, err := os.ReadFile(filepath.Join(dir, "banned-ips.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decodeIPBanSeed(t, bans), decodeIPBanSeed(t, []byte(ipLoginBans))) {
		t.Fatalf("IP ban records changed: %s", bans)
	}
	_ = holder.conn.Close()
	_ = operator.conn.Close()
	closed := waitForStatusVisibility(t, addr, func(status statusVisibilityFields) bool { return status.Players.Online == 0 })
	if closed.Players.Online != 0 || closed.Players.Max != 2 {
		t.Fatalf("terminal Status = %d/%d, want 0/2", closed.Players.Online, closed.Players.Max)
	}
	t.Log("terminal Status 0/2 and both seed files retained")
}

func checkIPBanLogin(t *testing.T, addr, name, phase string, want map[string]any) {
	t.Helper()
	source := net.IPv4(127, 0, 0, 2)
	dialer := net.Dialer{Timeout: 10 * time.Second, LocalAddr: &net.TCPAddr{IP: source}}
	conn, err := dialer.Dial("tcp4", addr)
	if err != nil {
		t.Fatalf("%s dial from %s: %v", phase, source, err)
	}
	defer conn.Close()
	if local, ok := conn.LocalAddr().(*net.TCPAddr); !ok || !local.IP.Equal(source) {
		t.Fatalf("%s local socket = %v, want %s", phase, conn.LocalAddr(), source)
	}
	if err := conn.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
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
	if err != nil || packet.ID != server.IDLoginDisconnect {
		t.Fatalf("%s first Login packet = %#x, error %v, want Disconnect", phase, packet.ID, err)
	}
	r := protocol.NewPacketReader(packet.Data)
	body, err := r.String()
	var root map[string]any
	if err != nil || r.Remaining() != 0 || json.Unmarshal([]byte(body), &root) != nil {
		t.Fatalf("%s invalid Login Disconnect body %x: %v", phase, packet.Data, err)
	}
	if !reflect.DeepEqual(root, want) {
		t.Fatalf("%s Login Disconnect = %s, want %v", phase, body, want)
	}
	next, err := reader.ReadPacket()
	if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("%s Login Disconnect did not close: next packet %#x, error %v", phase, next.ID, err)
	}
	t.Logf("%s source %s first Login packet %#x JSON %s then closure", phase, source, packet.ID, body)
}

// Vanilla rewrites its stored timestamp using the process time zone on launch.
func decodeIPBanSeed(t *testing.T, body []byte) []map[string]string {
	t.Helper()
	var bans []map[string]string
	if err := json.Unmarshal(body, &bans); err != nil {
		t.Fatal(err)
	}
	for _, ban := range bans {
		created, err := time.Parse("2006-01-02 15:04:05 -0700", ban["created"])
		if err != nil {
			t.Fatal(err)
		}
		ban["created"] = created.UTC().Format(time.RFC3339)
	}
	return bans
}
