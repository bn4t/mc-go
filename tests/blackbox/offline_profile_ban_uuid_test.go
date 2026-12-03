//go:build blackbox

package blackbox

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type offlineBanProbeEntry struct {
	UUID    string  `json:"uuid"`
	Name    string  `json:"name"`
	Created string  `json:"created"`
	Source  string  `json:"source"`
	Expires string  `json:"expires"`
	Reason  *string `json:"reason,omitempty"`
}

func TestOfflineJavaProfileBanUUIDParity(t *testing.T) {
	const uuidMatch, storedAlias = "BanUUIDIdentity", "PriorBanName"
	const nameMatch, wrongAccount = "BanNameIdentity", "OtherBanAccount"
	const exact = "BanExactProfile"
	const entryFile = "banned-players.json"
	const capacity = 4
	uuidReason, nameReason := "Matching profile UUID record", "Matching stored name record"
	entry := func(account, storedName string, reason *string) offlineBanProbeEntry {
		return offlineBanProbeEntry{
			UUID: server.DashUUID(offlineUUIDBlackbox(account)), Name: storedName,
			Created: "2025-10-09 04:05:06 +0000", Source: "Server", Expires: "forever", Reason: reason,
		}
	}
	rows := []struct {
		label, name, want string
		entry             offlineBanProbeEntry
		wantArg           any
	}{
		{"uuid-only", uuidMatch, "login-disconnect", entry(uuidMatch, storedAlias, &uuidReason), uuidReason},
		{"name-only", nameMatch, "play", entry(wrongAccount, nameMatch, &nameReason), nameReason},
		{"exact", exact, "login-disconnect", entry(exact, exact, nil), map[string]any{"translate": "multiplayer.disconnect.banned.reason.default"}},
	}
	entries := make([]offlineBanProbeEntry, 0, len(rows))
	reasons := make(map[statusSampleJSON]string, len(rows))
	for _, row := range rows {
		entries = append(entries, row.entry)
		rawReason := ""
		if row.entry.Reason != nil {
			rawReason = strconv.Quote(*row.entry.Reason)
		}
		reasons[statusSampleJSON{Name: row.entry.Name, ID: row.entry.UUID}] = rawReason
	}
	bans, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{entryFile: string(bans), "whitelist.json": "[]"}
	wantTyped, err := normalizeOfflineBanProbeEntries(bans)
	if err != nil {
		t.Fatal(err)
	}

	for _, leg := range []string{"vanilla", "mc-go"} {
		t.Run(leg, func(t *testing.T) {
			dir := t.TempDir()
			output := os.Getenv("MCGO_OFFLINE_BAN_RECEIPT")
			if output != "" {
				if err := os.WriteFile(filepath.Join(output, leg+"-seed.json"), bans, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			capture := func(phase string) {
				t.Helper()
				got, err := os.ReadFile(filepath.Join(dir, entryFile))
				if err != nil {
					t.Fatal(err)
				}
				if output != "" {
					if err := os.WriteFile(filepath.Join(output, leg+"-"+phase+".json"), got, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				gotTyped, err := normalizeOfflineBanProbeEntries(got)
				if err != nil || !reflect.DeepEqual(gotTyped, wantTyped) {
					t.Errorf("%s typed ban records changed: %s, error %v", phase, got, err)
				}
				checkProfileBanRecords(t, dir, reasons)
				t.Logf("identity bans phase=%s sha256=%x byte_exact=%t", phase, sha256.Sum256(got), bytes.Equal(bans, got))
			}
			port, ok := freePort()
			if !ok {
				t.Skip("loopback binds blocked in this environment")
			}
			t.Cleanup(func() { capture("after-stop") })
			var addr string
			if leg == "vanilla" {
				jar := blackboxJar(t)
				var say func(string)
				var wait func() int
				addr, say, wait = vanillaConsole(t, jar, port, map[string]string{
					"white-list": "false", "enforce-whitelist": "false", "max-players": "4",
					"view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
				}, files, dir)
				t.Cleanup(func() {
					say("stop")
					if code := wait(); code != 0 {
						t.Errorf("vanilla shutdown exit = %d", code)
					}
				})
			} else {
				for name, body := range files {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				addr = startMcGoCfg(t, port, func(s *server.Server) {
					s.ServerDir, s.MaxPlayers, s.ViewDistance, s.SimulationDistance = dir, capacity, 2, 2
					s.NetworkCompressionThreshold = -1
					if err := s.LoadAdminFiles(); err != nil {
						t.Fatal(err)
					}
				})
			}
			capture("loaded")
			for i, row := range rows {
				t.Run(row.label, func(t *testing.T) {
					status := waitForStatusVisibility(t, addr, func(s statusVisibilityFields) bool {
						return s.Players.Online == 0
					})
					if status.Players.Max != capacity || status.Players.Online != 0 {
						t.Fatalf("before Login capacity = %d/%d, want 0/%d", status.Players.Online, status.Players.Max, capacity)
					}
					t.Logf("identity case=%s login=%s offline_uuid=%s stored_name=%s stored_uuid=%s capacity=%d/%d",
						row.label, row.name, server.DashUUID(offlineUUIDBlackbox(row.name)), row.entry.Name, row.entry.UUID,
						status.Players.Online, status.Players.Max)
					observation := probeOfflineJavaBan(t, addr, row.name, row.wantArg, int64(8650+i))
					t.Logf("identity_result match=%s outcome=%s", row.label, observation)
					if observation != row.want {
						t.Errorf("ban match %s outcome = %s, want %s", row.label, observation, row.want)
					}
				})
			}
		})
	}
}

// Vanilla can reorder complete rows and express Created in the JVM's local
// offset. Compare UUID-keyed records and the exact instant while retaining
// the original JSON receipts, including reason presence and field types.
func normalizeOfflineBanProbeEntries(body []byte) (map[string]map[string]any, error) {
	var rows []map[string]any
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	out := make(map[string]map[string]any, len(rows))
	for _, row := range rows {
		uuid, ok := row["uuid"].(string)
		if !ok || uuid == "" || out[uuid] != nil {
			return nil, fmt.Errorf("invalid or repeated UUID in %v", row)
		}
		created, ok := row["created"].(string)
		if !ok {
			return nil, fmt.Errorf("invalid created field in %v", row)
		}
		instant, err := time.Parse("2006-01-02 15:04:05 -0700", created)
		if err != nil {
			return nil, err
		}
		row["created"] = instant.UTC()
		out[uuid] = row
	}
	return out, nil
}

func probeOfflineJavaBan(t *testing.T, addr, name string, argument any, nonce int64) string {
	t.Helper()
	conn, reader, writer := loginStart(t, addr, name)
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
		t.Fatal(err)
	}
	peer := playSession{conn: conn, pr: reader, pw: writer}
	first, err := reader.ReadPacket()
	if err != nil {
		t.Fatalf("first Login packet: %v", err)
	}
	t.Logf("first Login id=%#x body=%x", first.ID, first.Data)
	r := protocol.NewPacketReader(first.Data)
	switch first.ID {
	case server.IDLoginDisconnect:
		text, err := r.String()
		var got map[string]any
		want := map[string]any{"translate": "multiplayer.disconnect.banned.reason", "with": []any{argument}}
		if err != nil || r.Remaining() != 0 || json.Unmarshal([]byte(text), &got) != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Login Disconnect %q: %v, want %#v", text, err, want)
		}
		follow, err := reader.ReadPacket()
		if !errors.Is(err, io.EOF) {
			t.Fatalf("after Login Disconnect packet %#x, error %v, want EOF", follow.ID, err)
		}
		t.Logf("Login Disconnect JSON %s then EOF", text)
		return "login-disconnect"
	case server.IDLoginSuccess:
		uuid, uuidErr := r.UUID()
		gotName, nameErr := r.String()
		properties, propsErr := r.VarInt()
		_, sessionErr := r.UUID()
		if uuidErr != nil || nameErr != nil || propsErr != nil || sessionErr != nil ||
			uuid != offlineUUIDBlackbox(name) || gotName != name || properties != 0 || r.Remaining() != 0 {
			t.Fatalf("invalid offline Login Success body %x", first.Data)
		}
		t.Logf("Login Success name=%s offline_uuid=%s", gotName, server.DashUUID(uuid))
		appearanceWrite(t, peer, server.IDLoginAcknowledged, nil)
		appearanceWrite(t, peer, server.IDConfigClientInformation, appearanceSettings(0x7f, 1))
		finish, err := readCapacityConfiguration(peer, true, nil)
		if err != nil || finish.ID != server.IDConfigFinish || len(finish.Data) != 0 {
			t.Fatalf("Configuration finish packet %#x body %x, error %v", finish.ID, finish.Data, err)
		}
		appearanceWrite(t, peer, server.IDConfigFinishAck, nil)
		if id := readCapacityPlay(t, peer, name); id == 0 {
			t.Fatal("no Play Join Game")
		}
		visibilityPing(t, peer, nonce, nil)
		checkReentryStatus(t, addr, "admitted after exact Pong", offlineStatusSample(name))
		t.Logf("Play Pong exact nonce=%d", nonce)
		return "play"
	default:
		t.Fatalf("unexpected first Login packet %#x", first.ID)
		return ""
	}
}
