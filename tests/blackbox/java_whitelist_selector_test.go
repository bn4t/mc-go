//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const whitelistSelectorOperator = "WhiteSelOp"
const whitelistSelectorZed = "WhiteSelZed"
const whitelistSelectorAda = "WhiteSelAda"
const whitelistSelectorSeed = "[]"

type whitelistSelectorRow struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

func TestJavaWhitelistSelectorParity(t *testing.T) {
	files := map[string]string{
		"ops.json":       opsJSONFor(whitelistSelectorOperator),
		"whitelist.json": whitelistSelectorSeed,
	}
	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked")
		}
		dir := t.TempDir()
		addr, _, _ := vanillaConsole(t, jar, port, map[string]string{
			"max-players": "3", "view-distance": "2", "simulation-distance": "2",
			"network-compression-threshold": "-1",
		}, files, dir)
		checkWhitelistSelectors(t, addr, dir)
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked")
		}
		dir := t.TempDir()
		for filename, body := range files {
			if err := os.WriteFile(filepath.Join(dir, filename), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			s.ServerDir, s.OpsRequired = dir, true
			s.MaxPlayers, s.ViewDistance, s.SimulationDistance = 3, 2, 2
			s.NetworkCompressionThreshold = -1
			if err := s.LoadAdminFiles(); err != nil {
				t.Fatal(err)
			}
		})
		checkWhitelistSelectors(t, addr, dir)
	})
}

func checkWhitelistSelectors(t *testing.T, addr, dir string) {
	t.Helper()
	joinOrder := []string{whitelistSelectorOperator, whitelistSelectorZed, whitelistSelectorAda}
	var peers []playSession
	var roster []statusSampleJSON
	for i, name := range joinOrder {
		peer, outcome := capacityLogin(t, addr, name, "whitelist selector "+name)
		if outcome != "Play" {
			t.Fatalf("%s entered %s, want Play", name, outcome)
		}
		visibilityPing(t, peer, int64(9600+i), nil)
		peers = append(peers, peer)
		roster = append(roster, offlineStatusSample(name))
	}
	op := peers[0]
	checkReentryStatus(t, addr, "three live selector profiles", roster...)
	appearanceFence(t, op, "whitelist-selector-ready", nil)
	path := filepath.Join(dir, "whitelist.json")
	seed := checkWhitelistSelectorRows(t, path, "seed")
	checkWhitelistSelectorCommand(t, op, "whitelist add @s",
		whitelistSelectorReply{key: "argument.player.entities"}, whitelistSelectorReply{})
	if after := checkWhitelistSelectorRows(t, path, "@s"); !bytes.Equal(after, seed) {
		t.Fatalf("@s changed the whitelist file from %q to %q", seed, after)
	}

	checkWhitelistSelectorCommand(t, op, "whitelist add "+whitelistSelectorAda,
		whitelistSelectorSuccess(whitelistSelectorAda))
	checkWhitelistSelectorRows(t, path, "literal", whitelistSelectorAda)

	match := "whitelist add @a[name=" + whitelistSelectorZed + "]"
	checkWhitelistSelectorCommand(t, op, match, whitelistSelectorSuccess(whitelistSelectorZed))
	matched := checkWhitelistSelectorRows(t, path, match, whitelistSelectorAda, whitelistSelectorZed)

	noMatch := "whitelist add @a[name=WhiteSelAbsent]"
	checkWhitelistSelectorCommand(t, op, noMatch, whitelistSelectorReply{key: "argument.entity.notfound.player"})
	after := checkWhitelistSelectorRows(t, path, noMatch, whitelistSelectorAda, whitelistSelectorZed)
	if !bytes.Equal(after, matched) {
		t.Fatalf("no-match selector changed the whitelist file from %q to %q", matched, after)
	}

	// Start the all-player case with an empty file and the same admitted players.
	if err := os.WriteFile(path, []byte(whitelistSelectorSeed), 0o600); err != nil {
		t.Fatal(err)
	}
	checkAdminCommandReply(t, op, "whitelist reload", "commands.whitelist.reloaded")
	checkWhitelistSelectorRows(t, path, "reloaded empty")
	checkWhitelistSelectorCommand(t, op, "whitelist add @a",
		whitelistSelectorSuccess(whitelistSelectorOperator), whitelistSelectorSuccess(whitelistSelectorZed),
		whitelistSelectorSuccess(whitelistSelectorAda))
	checkWhitelistSelectorRows(t, path, "@a", whitelistSelectorAda, whitelistSelectorZed, whitelistSelectorOperator)

	for i, peer := range peers {
		visibilityPing(t, peer, int64(9610+i), nil)
	}
	checkReentryStatus(t, addr, "same live roster after commands", roster...)
	for _, peer := range peers {
		_ = peer.conn.Close()
	}
	empty := waitForStatusVisibility(t, addr, func(status statusVisibilityFields) bool {
		return status.Players.Online == 0
	})
	if empty.Players.Online != 0 || empty.Players.Max != 3 {
		t.Fatalf("terminal Status %d/%d, want 0/3", empty.Players.Online, empty.Players.Max)
	}
	t.Log("terminal Status 0/3")
}

type whitelistSelectorReply struct {
	key, player string
}

func whitelistSelectorSuccess(player string) whitelistSelectorReply {
	return whitelistSelectorReply{key: "commands.whitelist.add.success", player: player}
}

func checkWhitelistSelectorCommand(t *testing.T, op playSession, command string, want ...whitelistSelectorReply) {
	t.Helper()
	sendCommand(t, op.pw, command)
	sendCommand(t, op.pw, "time query gametime")
	var replies int
	appearanceReadUntil(t, op, func(p protocol.Packet) bool {
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		r := bytes.NewReader(p.Data)
		value, err := nbt.ReadUnnamed(r)
		overlay, overlayErr := r.ReadByte()
		if err != nil || overlayErr != nil || overlay != 0 || r.Len() != 0 {
			t.Fatalf("invalid System Chat packet for %q, body %x", command, p.Data)
		}
		key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
		if ok && key == "commands.time.query.gametime" {
			if len(args) != 1 {
				t.Fatalf("invalid game-time fence %#v", value)
			}
			if _, ok := unwrapComponentArgument(args[0]).(int64); !ok {
				t.Fatalf("invalid game-time fence argument %#v", args[0])
			}
			return true
		}
		t.Logf("command=%q reply=%d packet=%#x key=%q args=%#v NBT=%#v body=%x",
			command, replies+1, p.ID, key, args, value, p.Data)
		if replies >= len(want) {
			t.Fatalf("unexpected reply for %q: %#v", command, value)
		}
		expected := want[replies]
		replies++
		if expected.key == "" {
			if fmt.Sprintf("%x", p.Data) != whitelistSelfSelectorContext {
				t.Fatalf("wrong @s parse context %#v", value)
			}
		} else if key != expected.key {
			t.Fatalf("%q reply key %q, want %q", command, key, expected.key)
		} else if expected.player == "" {
			if len(args) != 0 {
				t.Fatalf("%q reply arguments %#v, want none", command, args)
			}
		} else if len(args) != 1 || args[0] != expected.player {
			t.Fatalf("%q reply arguments %#v, want %q", command, args, expected.player)
		}
		return false
	})
	if replies != len(want) {
		t.Fatalf("%q produced %d replies before the typed command fence, want %d", command, replies, len(want))
	}
}

func checkWhitelistSelectorRows(t *testing.T, path, phase string, names ...string) []byte {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rows []whitelistSelectorRow
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatalf("%s invalid whitelist body %q, error %v", phase, body, err)
	}
	t.Logf("whitelist phase=%q ordered rows=%+v file=%q", phase, rows, body)
	if len(rows) != len(names) {
		t.Fatalf("%s whitelist rows %v, want %v", phase, rows, names)
	}
	for i, name := range names {
		want := whitelistSelectorRow{Name: name, UUID: offlineStatusSample(name).ID}
		if rows[i] != want {
			t.Fatalf("%s row %d = %v, want %v", phase, i, rows[i], want)
		}
	}
	return body
}

// Command context with the cursor at the end of the self selector.
const whitelistSelfSelectorContext = "0a080005636f6c6f72000372656409000565787472610a000000010a000b636c69636b5f6576656e7408000661637469" +
	"6f6e000f737567676573745f636f6d6d616e64080007636f6d6d616e6400112f77686974656c69737420616464204073" +
	"00080005636f6c6f7200046772617909000565787472610a0000000308000000032e2e2e00080000000a697374206164" +
	"6420407300080005636f6c6f7200037265640100066974616c6963010800097472616e736c6174650014636f6d6d616e" +
	"642e636f6e746578742e6865726500080004746578740000000800047465787400000000"
