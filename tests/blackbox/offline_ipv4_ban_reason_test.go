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
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestOfflineJavaIPv4BanReasonParity(t *testing.T) {
	const (
		operator       = "IPv4BanOperator"
		custom         = "Custom IPv4 ban fixture"
		sentinel       = "127.0.0.4"
		sentinelReason = "Saved reason sentinel"
		seed           = `[{"ip":"127.0.0.2","created":"2026-12-03 00:00:00 +0000","source":"LocalFixture","expires":"forever","reason":"` + custom + `"},
{"ip":"127.0.0.3","created":"2026-12-03 00:00:00 +0000","source":"LocalFixture","expires":"forever"}]` + "\n"
	)
	cases := []struct {
		label, name, source string
		argument            any
	}{
		{"custom", "IPv4BanCustom", "127.0.0.2", custom},
		{"default", "IPv4BanDefault", "127.0.0.3", map[string]any{"translate": "multiplayer.disconnect.banned.reason.default"}},
	}
	listed := []map[string]string{{"uuid": offlineStatusSample(operator).ID, "name": operator}}
	for _, row := range cases {
		listed = append(listed, map[string]string{"uuid": offlineStatusSample(row.name).ID, "name": row.name})
	}
	whitelist, err := json.Marshal(listed)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"ops.json": opsJSONFor(operator), "whitelist.json": string(whitelist), "banned-ips.json": seed}
	runJavaWhitelistFixture(t, files, func(t *testing.T, addr, dir string) {
		wantRecords := ipv4ReasonRecords(t, []byte(seed))
		checkRecords := func(t *testing.T, phase string, withSentinel bool) {
			t.Helper()
			body, err := os.ReadFile(filepath.Join(dir, "banned-ips.json"))
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s persisted IPv4 records: %s", phase, body)
			rows := ipv4ReasonRecords(t, body)
			if withSentinel {
				row := rows[sentinel]
				if row["reason"] != sentinelReason || row["source"] != operator || row["expires"] != "forever" {
					t.Fatalf("%s invalid ban-ip sentinel: %v", phase, row)
				}
				delete(rows, sentinel)
			}
			if !reflect.DeepEqual(rows, wantRecords) {
				t.Fatalf("%s persisted typed bans = %v, want %v", phase, rows, wantRecords)
			}
		}
		checkRecords(t, "loaded", false)
		op, outcome := capacityLogin(t, addr, operator, "ordinary-loopback operator")
		if outcome != "Play" {
			t.Fatalf("operator outcome = %s, want Play", outcome)
		}
		defer op.conn.Close()
		conn, ok := op.conn.(net.Conn)
		if !ok {
			t.Fatalf("operator transport = %T, want net.Conn", op.conn)
		}
		if local, ok := conn.LocalAddr().(*net.TCPAddr); !ok || !local.IP.Equal(net.IPv4(127, 0, 0, 1)) {
			t.Fatalf("operator source = %v, want 127.0.0.1", conn.LocalAddr())
		}
		opRow := offlineStatusSample(operator)
		spare := func(t *testing.T) {
			t.Helper()
			checkReentryStatus(t, addr, "operator only with spare capacity", opRow)
			if status := fetchStatus(t, addr); status.Players.Online != 1 || status.Players.Max != 2 {
				t.Fatalf("capacity Status = %d/%d, want 1/2", status.Players.Online, status.Players.Max)
			}
		}
		for phase, mode := range []string{"off", "active"} {
			t.Run(mode, func(t *testing.T) {
				if mode == "active" {
					checkAdminCommandReply(t, op, "whitelist on", "commands.whitelist.enabled")
					for i, row := range cases {
						safe, outcome := capacityLogin(t, addr, row.name, "listed profile from normal loopback")
						if outcome != "Play" {
							t.Fatalf("listed %s from ordinary loopback outcome = %s, want Play", row.name, outcome)
						}
						defer safe.conn.Close()
						visibilityPing(t, safe, int64(8700+i), nil)
						checkReentryStatus(t, addr, "active-whitelist eligible profile", opRow, offlineStatusSample(row.name))
						_ = safe.conn.Close()
						spare(t)
					}
				}
				for _, row := range cases {
					t.Run(row.label, func(t *testing.T) {
						spare(t)
						checkOfflineIPv4LoginReason(t, addr, row.source, row.name, row.argument)
					})
				}
				visibilityPing(t, op, int64(8710+phase), nil)
				spare(t)
				checkRecords(t, mode, false)
			})
		}
		checkAdminCommandReply(t, op, "ban-ip "+sentinel+" "+sentinelReason, "commands.banip.success", sentinel, sentinelReason)
		checkRecords(t, "after ban-ip", true)
		checkAdminCommandReply(t, op, "pardon-ip "+sentinel, "commands.pardonip.success", sentinel)
		checkRecords(t, "after pardon-ip", false)
		visibilityPing(t, op, 8712, nil)
		spare(t)
		_ = op.conn.Close()
		closed := waitForStatusVisibility(t, addr, func(status statusVisibilityFields) bool { return status.Players.Online == 0 })
		if closed.Players.Online != 0 || closed.Players.Max != 2 {
			t.Fatalf("terminal Status = %d/%d, want 0/2", closed.Players.Online, closed.Players.Max)
		}
	})
}

func ipv4ReasonRecords(t *testing.T, body []byte) map[string]map[string]string {
	t.Helper()
	rows := make(map[string]map[string]string)
	for _, row := range decodeIPBanSeed(t, body) {
		ip := row["ip"]
		if ip == "" || rows[ip] != nil {
			t.Fatalf("invalid or repeated IP-ban row: %v", row)
		}
		rows[ip] = row
	}
	return rows
}

func checkOfflineIPv4LoginReason(t *testing.T, addr, host, name string, argument any) {
	t.Helper()
	got := readOfflineIPv4LoginReason(t, addr, host, name)
	if !reflect.DeepEqual(got, argument) {
		t.Errorf("IP-ban Login reason argument = %#v, want %#v", got, argument)
	}
}

func readOfflineIPv4LoginReason(t *testing.T, addr, host, name string) any {
	t.Helper()
	source := net.ParseIP(host)
	dialer := net.Dialer{Timeout: 10 * time.Second, LocalAddr: &net.TCPAddr{IP: source}}
	conn, err := dialer.Dial("tcp4", addr)
	if err != nil {
		t.Fatalf("dial from %s: %v", source, err)
	}
	defer conn.Close()
	if local, ok := conn.LocalAddr().(*net.TCPAddr); !ok || !local.IP.Equal(source) {
		t.Fatalf("local socket = %v, want %s", conn.LocalAddr(), source)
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
	first, err := reader.ReadPacket()
	if err != nil || first.ID != server.IDLoginDisconnect {
		t.Fatalf("first Login packet %#x body %x, error %v, want Disconnect", first.ID, first.Data, err)
	}
	r := protocol.NewPacketReader(first.Data)
	body, err := r.String()
	var root map[string]any
	if err != nil || r.Remaining() != 0 || json.Unmarshal([]byte(body), &root) != nil {
		t.Fatalf("invalid IP-ban Login Disconnect %q: %v", body, err)
	}
	args, ok := root["with"].([]any)
	if len(root) != 2 || root["translate"] != "multiplayer.disconnect.banned_ip.reason" || !ok || len(args) != 1 {
		t.Fatalf("unexpected IP-ban Login Disconnect = %s", body)
	}
	next, err := reader.ReadPacket()
	if !errors.Is(err, io.EOF) {
		t.Fatalf("after Login Disconnect packet %#x, error %v, want EOF", next.ID, err)
	}
	t.Logf("source=%s first Login Disconnect id=%#x body=%x JSON=%s then EOF", source, first.ID, first.Data, body)
	return args[0]
}
