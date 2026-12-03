//go:build blackbox

package blackbox

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJavaBanIPCommandReasonParity(t *testing.T) {
	const (
		operator = "IPReasonOp"
		display  = "Banned by an operator."
	)
	cases := []struct {
		label, source, name, suffix string
		argument                    any
		reasonPresent               bool
	}{
		{"omitted", "127.0.0.2", "BanIPDefault", "", map[string]any{"translate": "multiplayer.disconnect.banned.reason.default"}, false},
		{"explicit", "127.0.0.3", "BanIPExplicit", " " + display, display, true},
	}
	files := map[string]string{"ops.json": opsJSONFor(operator), "banned-ips.json": "[]\n"}
	runJavaWhitelistFixture(t, files, func(t *testing.T, addr, dir string) {
		op, outcome := capacityLogin(t, addr, operator, "ordinary-loopback operator")
		if outcome != "Play" {
			t.Fatalf("operator outcome = %s, want Play", outcome)
		}
		defer op.conn.Close()
		checkCapacity := func(t *testing.T) {
			t.Helper()
			checkReentryStatus(t, addr, "operator only with spare capacity", offlineStatusSample(operator))
			if status := fetchStatus(t, addr); status.Players.Online != 1 || status.Players.Max != 2 {
				t.Fatalf("capacity Status = %d/%d, want 1/2", status.Players.Online, status.Players.Max)
			}
		}
		var prior map[string]map[string]string
		for index, row := range cases {
			t.Run(row.label, func(t *testing.T) {
				checkCapacity(t)
				replyArg := readBanIPCommandReason(t, op, "ban-ip "+row.source+row.suffix, row.source)
				if !reflect.DeepEqual(replyArg, row.argument) {
					t.Errorf("typed command reason = %#v, want %#v", replyArg, row.argument)
				}
				body, err := os.ReadFile(filepath.Join(dir, "banned-ips.json"))
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("persisted IPv4 records: %s", body)
				saved := ipv4ReasonRecords(t, body)
				entry, ok := saved[row.source]
				if !ok || len(saved) != index+1 || entry["source"] != operator || entry["expires"] != "forever" {
					t.Fatalf("saved IPv4 command entries = %#v", saved)
				}
				for source, record := range prior {
					if !reflect.DeepEqual(saved[source], record) {
						t.Fatalf("existing record = %#v, want %#v", saved[source], record)
					}
				}
				prior = saved
				loginArg := readOfflineIPv4LoginReason(t, addr, row.source, row.name)
				reason, present := entry["reason"]
				if present != row.reasonPresent || present && reason != display {
					t.Errorf("saved reason = %q, present = %t, want literal %q only when present = %t", reason, present, display, row.reasonPresent)
				}
				if !reflect.DeepEqual(loginArg, row.argument) {
					t.Errorf("typed Login reason = %#v, want %#v", loginArg, row.argument)
				}
				t.Logf("ban_ip_command label=%s source=%s command_argument=%#v saved_reason_present=%t saved_reason=%q login_argument=%#v eof=true", row.label, row.source, replyArg, present, reason, loginArg)
				visibilityPing(t, op, int64(8720+index), nil)
				checkCapacity(t)
			})
		}
	})
}

func readBanIPCommandReason(t *testing.T, op playSession, command, source string) any {
	t.Helper()
	sendCommand(t, op.pw, command)
	var reason any
	appearanceReadUntil(t, op, func(p protocol.Packet) bool {
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		r := bytes.NewReader(p.Data)
		root, err := nbt.ReadUnnamed(r)
		component, _ := root.(map[string]any)
		if err != nil || component["translate"] != "commands.banip.success" {
			return false
		}
		overlay, err := r.ReadByte()
		if err != nil || overlay != 0 || r.Len() != 0 {
			t.Fatalf("%s invalid System Chat body %x", command, p.Data)
		}
		args := nbtArgs(component)
		if len(args) != 2 || unwrapComponentArgument(args[0]) != source {
			t.Fatalf("%s translated arguments = %#v, want source %s and reason", command, args, source)
		}
		reason = unwrapComponentArgument(args[1])
		t.Logf("%s System Chat id=%#x body=%x typed=%#v", command, p.ID, p.Data, component)
		return true
	})
	return reason
}
