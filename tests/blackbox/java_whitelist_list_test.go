//go:build blackbox

package blackbox

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJavaWhitelistListParity(t *testing.T) {
	const operator = "WhiteListOp"
	for _, row := range []struct {
		name  string
		names []string
		order []string
	}{
		{"one", []string{"WhiteListCato"}, []string{"WhiteListCato"}},
		{"many", []string{"WhiteListZed", "WhiteListCato", "WhiteListAda"}, []string{"WhiteListCato", "WhiteListAda", "WhiteListZed"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			entries := make([]map[string]string, 0, len(row.names))
			for _, name := range row.names {
				entries = append(entries, map[string]string{"uuid": server.DashUUID(offlineUUIDBlackbox(name)), "name": name})
			}
			seed, err := json.Marshal(entries)
			if err != nil {
				t.Fatal(err)
			}
			seed = append(seed, '\n')
			t.Logf("input file order %v SHA-256 %x", row.names, sha256.Sum256(seed))
			files := map[string]string{"ops.json": opsJSONFor(operator), "whitelist.json": string(seed)}
			runJavaWhitelistFixture(t, files, func(t *testing.T, addr, dir string) {
				path := filepath.Join(dir, "whitelist.json")
				before, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(before, seed) {
					t.Fatalf("startup changed whitelist bytes: %q, %v", before, err)
				}
				t.Logf("boot file SHA-256 %x", sha256.Sum256(before))
				op, outcome := capacityLogin(t, addr, operator, "whitelist list operator")
				if outcome != "Play" {
					t.Fatalf("operator outcome = %s, want Play", outcome)
				}
				checkAdminCommandReply(t, op, "whitelist on", "commands.whitelist.enabled")
				visibilityPing(t, op, 9740, nil)
				checkWhitelistListReply(t, op, row.order)
				checkReentryStatus(t, addr, "list operator remains live", offlineStatusSample(operator))
				if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, before) {
					t.Fatalf("listing changed whitelist bytes: %q, %v", after, err)
				}
				t.Log("whitelist seed bytes retained")
				_ = op.conn.Close()
				status := waitForStatusVisibility(t, addr, func(s statusVisibilityFields) bool { return s.Players.Online == 0 })
				if status.Players.Online != 0 || status.Players.Max != 2 {
					t.Fatalf("terminal Status %d/%d, want 0/2", status.Players.Online, status.Players.Max)
				}
			})
		})
	}
}

func checkWhitelistListReply(t *testing.T, op playSession, names []string) {
	t.Helper()
	sendCommand(t, op.pw, "whitelist list")
	sendCommand(t, op.pw, "time query gametime")
	var replies int
	appearanceReadUntil(t, op, func(p protocol.Packet) bool {
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		r := bytes.NewReader(p.Data)
		value, err := nbt.ReadUnnamed(r)
		overlay, overlayErr := r.ReadByte()
		if err != nil || overlayErr != nil || overlay > 1 || r.Len() != 0 {
			t.Fatalf("invalid System Chat body %x", p.Data)
		}
		component, _ := value.(map[string]any)
		switch component["translate"] {
		case "commands.whitelist.list", "commands.whitelist.none":
			t.Logf("whitelist list System Chat %#x NBT %#v wire %x", p.ID, value, p.Data)
			want := map[string]any{"translate": "commands.whitelist.none"}
			if len(names) != 0 {
				want["translate"] = "commands.whitelist.list"
				want["with"] = nbt.List{Elem: nbt.TagCompound, Items: []any{
					map[string]any{"": int32(len(names))},
					map[string]any{"": strings.Join(names, ", ")},
				}}
			}
			if overlay != 0 || !reflect.DeepEqual(component, want) {
				t.Fatalf("whitelist list = %#v, want %#v", component, want)
			}
			replies++
		case "commands.time.query.gametime":
			args := nbtArgs(component)
			if overlay != 0 || len(args) != 1 {
				t.Fatalf("invalid command fence %#v", component)
			}
			if _, ok := unwrapComponentArgument(args[0]).(int64); !ok {
				t.Fatalf("unexpected game-time fence arguments %#v", args)
			}
			return true
		}
		return false
	})
	if replies != 1 {
		t.Fatalf("whitelist list returned %d replies before command fence, want one", replies)
	}
	visibilityPing(t, op, 9741, nil)
	t.Log("list reply complete at typed command fence and Play Pong")
}
