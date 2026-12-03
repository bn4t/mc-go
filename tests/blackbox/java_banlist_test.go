//go:build blackbox

package blackbox

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const banlistProbeOperator = "BanListOp"
const banlistOps = `[{"uuid":"868a74bc-0828-3c2a-b32f-162149edfe92","name":"BanListOp","level":4,"bypassesPlayerLimit":false}]` + "\n"
const banlistWhitelist = `[{"uuid":"868a74bc-0828-3c2a-b32f-162149edfe92","name":"BanListOp"}]` + "\n"
const banlistProfileSeed = `[{"uuid":"f0a55333-6532-3d69-ae31-463df7e78dfb","name":"BanListAda","source":"Profile Source A","created":"2000-01-01 00:00:00 +0000","expires":"forever"},{"uuid":"7e9d598f-f35d-3b70-a3c7-6f6d309e6e6c","name":"BanListZed","source":"Profile Source Z","reason":"Profile custom text","created":"2000-01-01 00:00:00 +0000","expires":"forever"}]` + "\n"
const banlistIPSeed = `[{"ip":"127.0.0.2","source":"Address Source 2","reason":"Address custom text","created":"2000-01-01 00:00:00 +0000","expires":"forever"},{"ip":"127.0.0.3","source":"Address Source 3","created":"2000-01-01 00:00:00 +0000","expires":"forever"}]` + "\n"

func TestJavaBanlistParity(t *testing.T) {
	for _, row := range []struct{ name, profiles, ips string }{
		{"seeded", banlistProfileSeed, banlistIPSeed},
		{"empty", "[]\n", "[]\n"},
	} {
		t.Run(row.name, func(t *testing.T) {
			files := map[string]string{
				"ops.json": banlistOps, "whitelist.json": banlistWhitelist,
				"banned-players.json": row.profiles, "banned-ips.json": row.ips,
			}
			t.Run("vanilla", func(t *testing.T) {
				jar := blackboxJar(t)
				port, ok := freePort()
				if !ok {
					t.Skip("loopback binds blocked in this environment")
				}
				dir := t.TempDir()
				addr, say, wait := vanillaConsole(t, jar, port, map[string]string{
					"server-ip": "127.0.0.1", "max-players": "2", "view-distance": "2",
					"simulation-distance": "2", "network-compression-threshold": "-1",
				}, files, dir)
				checkBanlistReplies(t, addr, dir, row.name == "seeded")
				say("stop")
				if code := wait(); code != 0 {
					t.Fatalf("Java stop exit = %d", code)
				}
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
				checkBanlistReplies(t, addr, dir, row.name == "seeded")
			})
		})
	}
}

func checkBanlistReplies(t *testing.T, addr, dir string, seeded bool) {
	t.Helper()
	before := make(map[string][]byte)
	for _, name := range []string{"whitelist.json", "banned-players.json", "banned-ips.json"} {
		path := filepath.Join(dir, name)
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		before[path] = body
	}
	op, outcome := capacityLogin(t, addr, banlistProbeOperator, "banlist operator from ordinary loopback")
	if outcome != "Play" {
		t.Fatalf("operator outcome %s, want Play", outcome)
	}
	checkAdminCommandReply(t, op, "whitelist on", "commands.whitelist.enabled")
	var profiles, addresses []map[string]any
	if seeded {
		profiles = []map[string]any{
			banlistLiteralReply("BanListZed", "Profile Source Z", "Profile custom text"),
			banlistDefaultReply("BanListAda", "Profile Source A"),
		}
		addresses = []map[string]any{
			banlistDefaultReply("127.0.0.3", "Address Source 3"),
			banlistLiteralReply("127.0.0.2", "Address Source 2", "Address custom text"),
		}
	}
	checkBanlistCommand(t, op, "banlist", 8690, append(profiles, addresses...))
	checkBanlistCommand(t, op, "banlist players", 8691, profiles)
	checkBanlistCommand(t, op, "banlist ips", 8692, addresses)
	checkReentryStatus(t, addr, "operator remains live", offlineStatusSample(banlistProbeOperator))
	_ = op.conn.Close()
	terminal := waitForStatusVisibility(t, addr, func(s statusVisibilityFields) bool { return s.Players.Online == 0 })
	if terminal.Players.Online != 0 || terminal.Players.Max != 2 {
		t.Fatalf("terminal Status = %d/%d, want 0/2", terminal.Players.Online, terminal.Players.Max)
	}
	for path, want := range before {
		if body, err := os.ReadFile(path); err != nil || !bytes.Equal(body, want) {
			t.Fatalf("%s changed during read-only queries: %s, %v", path, body, err)
		}
	}
	t.Log("terminal Status 0/2 and startup list file bytes retained")
}

func banlistLiteralReply(subject, source, reason string) map[string]any {
	return map[string]any{
		"translate": "commands.banlist.entry",
		"with":      nbt.List{Elem: nbt.TagString, Items: []any{subject, source, reason}},
	}
}

func banlistDefaultReply(subject, source string) map[string]any {
	return map[string]any{
		"translate": "commands.banlist.entry",
		"with": nbt.List{Elem: nbt.TagCompound, Items: []any{
			map[string]any{"": subject},
			map[string]any{"": source},
			map[string]any{"translate": "multiplayer.disconnect.banned.reason.default"},
		}},
	}
}

func checkBanlistCommand(t *testing.T, op playSession, command string, nonce int64, entries []map[string]any) {
	t.Helper()
	sendCommand(t, op.pw, command)
	sendCommand(t, op.pw, "time query gametime")
	var replies []map[string]any
	appearanceReadUntil(t, op, func(packet protocol.Packet) bool {
		root, key := banlistChatComponent(t, packet)
		switch key {
		case "commands.banlist.none", "commands.banlist.list", "commands.banlist.entry":
			replies = append(replies, root)
			t.Logf("%q reply %d packet %#x NBT %#v wire %x", command, len(replies), packet.ID, root, packet.Data)
		case "commands.time.query.gametime":
			args := nbtArgs(root)
			if len(args) != 1 {
				t.Fatalf("%q fence has invalid args %v", command, args)
			}
			switch unwrapComponentArgument(args[0]).(type) {
			case int32, int64:
			default:
				t.Fatalf("%q fence has invalid gametime %v", command, args)
			}
			return true
		}
		return false
	})
	want := []map[string]any{{"translate": "commands.banlist.none"}}
	if len(entries) != 0 {
		want[0] = map[string]any{
			"translate": "commands.banlist.list",
			"with":      nbt.List{Elem: nbt.TagInt, Items: []any{int32(len(entries))}},
		}
		want = append(want, entries...)
	}
	if !reflect.DeepEqual(replies, want) {
		t.Fatalf("%q replies = %#v, want %#v", command, replies, want)
	}
	visibilityPing(t, op, nonce, func(packet protocol.Packet) {
		_, key := banlistChatComponent(t, packet)
		if strings.HasPrefix(key, "commands.banlist.") {
			t.Fatalf("%q unexpected reply %q after command fence", command, key)
		}
	})
	t.Logf("%q complete at typed command fence and Pong %d", command, nonce)
}

func banlistChatComponent(t *testing.T, packet protocol.Packet) (map[string]any, string) {
	t.Helper()
	if packet.ID != server.IDPlaySystemChatCB {
		return nil, ""
	}
	r := bytes.NewReader(packet.Data)
	component, err := nbt.ReadUnnamed(r)
	overlay, overlayErr := r.ReadByte()
	if err != nil || overlayErr != nil || overlay > 1 || r.Len() != 0 {
		t.Fatalf("invalid System Chat payload %x", packet.Data)
	}
	root, _ := component.(map[string]any)
	key, _ := root["translate"].(string)
	if (strings.HasPrefix(key, "commands.banlist.") || key == "commands.time.query.gametime") && overlay != 0 {
		t.Fatalf("unexpected action bar for command reply %q", key)
	}
	return root, key
}
