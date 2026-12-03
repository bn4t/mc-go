//go:build blackbox

package blackbox

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type adminCompletionValue struct {
	Text    string
	Tooltip any
}

type adminCompletionReply struct {
	Start, Length int32
	Values        []adminCompletionValue
}

func TestJavaAdminCompletionParity(t *testing.T) {
	const (
		admin     = "TabAdmin"
		unlisted  = "aLpAlphaLive"
		listed    = "AlpBravoLive"
		otherUUID = "AlpZuluLive"
	)
	profileRow := func(name, identity string) map[string]string {
		return map[string]string{"name": name, "uuid": offlineStatusSample(identity).ID}
	}
	whitelist := []map[string]string{
		profileRow("AlpDeltaSaved", "AlpDeltaSaved"),
		profileRow(otherUUID, "OtherSavedTab"),
		profileRow("OldListedRow", listed),
		profileRow("alPAlphaSaved", "alPAlphaSaved"),
	}
	bans := make([]map[string]string, 0, 4)
	for _, name := range []string{"AlpZuluBan", "alpAlphaBan", "ALPdeltaBan", "ZuluBan"} {
		row := profileRow(name, name)
		row["created"], row["source"], row["expires"], row["reason"] =
			"2000-01-01 00:00:00 +0000", "CompletionFixture", "forever", "Seeded completion row"
		bans = append(bans, row)
	}
	cached := profileRow("AlpCachedOnly", "AlpCachedOnly")
	cached["expiresOn"] = "2099-01-01 00:00:00 +0000"
	encode := func(value any) string {
		t.Helper()
		body, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	files := map[string]string{
		"ops.json": encode([]playerLimitOperator{
			{Name: admin, UUID: offlineStatusSample(admin).ID, Level: 3},
			{Name: otherUUID, UUID: offlineStatusSample(otherUUID).ID, Level: 2},
		}),
		"whitelist.json": encode(whitelist), "banned-players.json": encode(bans),
		"usercache.json": encode([]map[string]string{cached}),
	}
	for _, filename := range []string{"ops.json", "whitelist.json", "banned-players.json", "usercache.json"} {
		t.Logf("input %s SHA-256 %x %s", filename, sha256.Sum256([]byte(files[filename])), files[filename])
	}

	for _, endpoint := range []string{"vanilla", "mc-go"} {
		t.Run(endpoint, func(t *testing.T) {
			port, ok := freePort()
			if !ok {
				t.Skip("loopback binds blocked in this environment")
			}
			dir := t.TempDir()
			var addr string
			if endpoint == "vanilla" {
				addr, _, _ = vanillaConsole(t, blackboxJar(t), port, map[string]string{
					"server-ip": "127.0.0.1", "max-players": "5", "white-list": "false",
					"view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
				}, files, dir)
			} else {
				addr = startMcGoCfg(t, port, func(s *server.Server) {
					for filename, body := range files {
						if err := os.WriteFile(filepath.Join(dir, filename), []byte(body), 0o600); err != nil {
							t.Fatal(err)
						}
					}
					s.ServerDir, s.OpsRequired = dir, true
					s.MaxPlayers, s.ViewDistance, s.SimulationDistance, s.NetworkCompressionThreshold = 5, 2, 2, -1
					if err := s.LoadAdminFiles(); err != nil {
						t.Fatal(err)
					}
				})
			}
			var peers []playSession
			var roster []statusSampleJSON
			for i, name := range []string{admin, otherUUID, listed, unlisted} {
				peer, outcome := capacityLogin(t, addr, name, "completion "+name)
				if outcome != "Play" {
					t.Fatalf("%s reached %s, want Play", name, outcome)
				}
				visibilityPing(t, peer, 9940+int64(i), nil)
				peers = append(peers, peer)
				roster = append(roster, offlineStatusSample(name))
			}
			checkReentryStatus(t, addr, "before suggestions", roster...)
			op := peers[0]
			before := completionSourceFiles(t, dir)
			check := func(peer playSession, transaction int32, input string, want adminCompletionReply) {
				t.Helper()
				if got := readAdminCompletion(t, peer, transaction, input); !reflect.DeepEqual(got, want) {
					t.Errorf("%q suggestions %#v, want %#v", input, got, want)
				}
			}
			timeControl := adminCompletionReply{
				Start: 10, Length: 1,
				Values: []adminCompletionValue{{Text: "minecraft:night"}, {Text: "minecraft:noon"}},
			}
			check(op, 9950, "/time set n", timeControl)
			selector := func(name, tooltip string) adminCompletionValue {
				return adminCompletionValue{Text: name, Tooltip: map[string]any{"translate": "argument.entity.selector." + tooltip}}
			}
			selectors := []adminCompletionValue{
				selector("@a", "allPlayers"), selector("@e", "allEntities"),
				selector("@n", "nearestEntity"), selector("@p", "nearestPlayer"),
				selector("@r", "randomPlayer"), selector("@s", "self"),
			}
			var transaction int32 = 9951
			for _, tc := range []struct {
				command string
				start   int32
				empty   []adminCompletionValue
				mixed   []adminCompletionValue
			}{
				{"/whitelist add ", 15,
					[]adminCompletionValue{{Text: unlisted}, {Text: otherUUID}, {Text: admin}},
					[]adminCompletionValue{{Text: unlisted}, {Text: otherUUID}}},
				{"/whitelist remove ", 18,
					[]adminCompletionValue{{Text: "alPAlphaSaved"}, {Text: "AlpDeltaSaved"}, {Text: otherUUID}, {Text: "OldListedRow"}},
					[]adminCompletionValue{{Text: "alPAlphaSaved"}, {Text: "AlpDeltaSaved"}, {Text: otherUUID}}},
				{"/ban ", 5,
					append(selectors[:len(selectors):len(selectors)], adminCompletionValue{Text: unlisted}, adminCompletionValue{Text: listed}, adminCompletionValue{Text: otherUUID}, adminCompletionValue{Text: admin}),
					[]adminCompletionValue{{Text: unlisted}, {Text: listed}, {Text: otherUUID}}},
				{"/pardon ", 8,
					[]adminCompletionValue{{Text: "alpAlphaBan"}, {Text: "ALPdeltaBan"}, {Text: "AlpZuluBan"}, {Text: "ZuluBan"}},
					[]adminCompletionValue{{Text: "alpAlphaBan"}, {Text: "ALPdeltaBan"}, {Text: "AlpZuluBan"}}},
			} {
				check(op, transaction, tc.command, adminCompletionReply{Start: tc.start, Values: tc.empty})
				check(op, transaction+1, tc.command+"aLp", adminCompletionReply{Start: tc.start, Length: 3, Values: tc.mixed})
				check(op, transaction+2, tc.command+"NoTabLabel", adminCompletionReply{})
				transaction += 3
			}
			check(op, transaction, "/ban @", adminCompletionReply{Start: 5, Length: 1, Values: selectors})
			transaction++

			// A level-2 operator can request the existing time completions.
			// The four administration arguments require level 3.
			lowerOperator := peers[1]
			check(lowerOperator, transaction, "/time set n", timeControl)
			transaction++
			for _, command := range []string{"/whitelist add ", "/whitelist remove ", "/ban ", "/pardon "} {
				check(lowerOperator, transaction, command, adminCompletionReply{})
				transaction++
			}
			after := completionSourceFiles(t, dir)
			if !reflect.DeepEqual(before, after) {
				t.Fatal("tab completion changed an admin source file")
			}
			for i, peer := range peers {
				visibilityPing(t, peer, 9964+int64(i), nil)
			}
			checkReentryStatus(t, addr, "after suggestions", roster...)
			for _, peer := range peers {
				_ = peer.conn.Close()
			}
			status := waitForStatusVisibility(t, addr, func(status statusVisibilityFields) bool { return status.Players.Online == 0 })
			if status.Players.Online != 0 || status.Players.Max != 5 {
				t.Fatalf("terminal Status %d/%d, want 0/5", status.Players.Online, status.Players.Max)
			}
			t.Log("terminal Status 0/5")
		})
	}
}

func readAdminCompletion(t *testing.T, op playSession, transaction int32, input string) adminCompletionReply {
	t.Helper()
	var request protocol.Buffer
	request.VarInt(transaction)
	request.String(input)
	appearanceWrite(t, op, server.IDPlayCommandSuggestionSB, request.Bytes())
	var response protocol.Packet
	appearanceReadUntil(t, op, func(packet protocol.Packet) bool {
		if packet.ID != server.IDPlayCommandSuggestionsCB {
			return false
		}
		response = packet
		return true
	})
	reader := bytes.NewReader(response.Data)
	tx, txErr := protocol.ReadVarInt(reader)
	start, startErr := protocol.ReadVarInt(reader)
	length, lengthErr := protocol.ReadVarInt(reader)
	count, countErr := protocol.ReadVarInt(reader)
	if err := errors.Join(txErr, startErr, lengthErr, countErr); err != nil || tx != transaction ||
		start < 0 || length < 0 || int(start)+int(length) > len(input) || count < 0 || int(count) > reader.Len()/2 {
		t.Fatalf("%q invalid suggestion response %x, error %v", input, response.Data, err)
	}
	out := adminCompletionReply{Start: start, Length: length}
	for i := int32(0); i < count; i++ {
		value, textErr := protocol.ReadString(reader)
		hasTooltip, tipErr := protocol.ReadBool(reader)
		if err := errors.Join(textErr, tipErr); err != nil {
			t.Fatalf("%q suggestion %d: %v", input, i, err)
		}
		entry := adminCompletionValue{Text: value}
		if hasTooltip {
			var err error
			entry.Tooltip, err = nbt.ReadUnnamed(reader)
			if err != nil {
				t.Fatalf("%q suggestion %d invalid tooltip: %v", input, i, err)
			}
		}
		out.Values = append(out.Values, entry)
	}
	if reader.Len() != 0 {
		t.Fatalf("%q suggestion response has %d trailing bytes", input, reader.Len())
	}
	t.Logf("suggest input=%q tx=%d range=(%d,%d) count=%d values=%+v wire=%x", input, tx, start, length, count, out.Values, response.Data)
	return out
}

func completionSourceFiles(t *testing.T, dir string) map[string][32]byte {
	t.Helper()
	files := make(map[string][32]byte, 2)
	for _, name := range []string{"whitelist.json", "banned-players.json"} {
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = sha256.Sum256(body)
		t.Logf("saved %s SHA-256 %x", name, files[name])
	}
	return files
}
