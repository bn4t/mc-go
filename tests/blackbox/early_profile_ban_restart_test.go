//go:build blackbox

package blackbox

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const (
	earlyBanOperator    = "EarlyBanOp"
	earlyBanDefault     = "EarlyBanDefault"
	earlyBanLiteral     = "EarlyBanLiteral"
	earlyBanLiteralText = "Banned by an operator."
)

func TestEarlyProfileBanRestartParity(t *testing.T) {
	var cache []map[string]string
	for _, name := range []string{earlyBanOperator, earlyBanDefault, earlyBanLiteral} {
		cache = append(cache, map[string]string{
			"name": name, "uuid": server.DashUUID(offlineUUIDBlackbox(name)), "expiresOn": "2099-01-01 00:00:00 +0000",
		})
	}
	cacheBytes, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"ops.json": opsJSONFor(earlyBanOperator), "usercache.json": string(cacheBytes)}
	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		dir := t.TempDir()
		start := func(t *testing.T, seed bool) string {
			port, ok := freePort()
			if !ok {
				t.Skip("loopback binds blocked in this environment")
			}
			var initialFiles map[string]string
			if seed {
				initialFiles = files
			}
			addr, say, wait := vanillaConsole(t, jar, port, map[string]string{
				"max-players": "2", "view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
			}, initialFiles, dir)
			t.Cleanup(func() {
				say("stop")
				if code := wait(); code != 0 {
					t.Errorf("stock server shutdown exit code = %d, want zero", code)
				}
			})
			return addr
		}
		checkEarlyProfileBanRestart(t, dir, start)
	})
	t.Run("mc-go", func(t *testing.T) {
		dir := t.TempDir()
		start := func(t *testing.T, seed bool) string {
			port, ok := freePort()
			if !ok {
				t.Skip("loopback binds blocked in this environment")
			}
			if seed {
				for name, body := range files {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			return startMcGoCfg(t, port, func(s *server.Server) {
				s.ServerDir, s.OpsRequired = dir, true
				s.MaxPlayers, s.ViewDistance, s.SimulationDistance = 2, 2, 2
				s.NetworkCompressionThreshold = -1
				if err := s.LoadAdminFiles(); err != nil {
					t.Fatal(err)
				}
			})
		}
		checkEarlyProfileBanRestart(t, dir, start)
	})
}

func checkEarlyProfileBanRestart(t *testing.T, dir string, start func(*testing.T, bool) string) {
	t.Helper()
	defaultArgument := map[string]any{"translate": "multiplayer.disconnect.banned.reason.default"}
	if !t.Run("before-restart", func(t *testing.T) {
		addr := start(t, true)
		op, outcome := capacityLogin(t, addr, earlyBanOperator, "profile ban operator")
		if outcome != "Play" {
			t.Fatalf("operator outcome = %s, want Play", outcome)
		}
		checkAdminCommandReply(t, op, "ban "+earlyBanDefault, "commands.ban.success", earlyBanDefault, "multiplayer.disconnect.banned.reason.default")
		checkAdminCommandReply(t, op, "ban "+earlyBanLiteral+" "+earlyBanLiteralText, "commands.ban.success", earlyBanLiteral, earlyBanLiteralText)
		visibilityPing(t, op, 8410, nil)
		checkEarlyProfileBanReply(t, addr, earlyBanDefault, defaultArgument)
		checkEarlyProfileBanReply(t, addr, earlyBanLiteral, earlyBanLiteralText)
	}) {
		return
	}
	checkProfileBanRecords(t, dir, map[statusSampleJSON]string{
		offlineStatusSample(earlyBanDefault): "",
		offlineStatusSample(earlyBanLiteral): strconv.Quote(earlyBanLiteralText),
	})
	t.Run("after-restart", func(t *testing.T) {
		addr := start(t, false)
		checkEarlyProfileBanReply(t, addr, earlyBanDefault, defaultArgument)
		checkEarlyProfileBanReply(t, addr, earlyBanLiteral, earlyBanLiteralText)
	})
}

func checkEarlyProfileBanReply(t *testing.T, addr, name string, wantArgument any) {
	t.Helper()
	conn, reader, _ := loginStart(t, addr, name)
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	packet, err := reader.ReadPacket()
	if err != nil || packet.ID != server.IDLoginDisconnect {
		t.Fatalf("%s first Login packet = %#x, error %v, want Disconnect", name, packet.ID, err)
	}
	r := protocol.NewPacketReader(packet.Data)
	body, err := r.String()
	var root map[string]any
	want := map[string]any{"translate": "multiplayer.disconnect.banned.reason", "with": []any{wantArgument}}
	if err != nil || r.Remaining() != 0 || json.Unmarshal([]byte(body), &root) != nil || !reflect.DeepEqual(root, want) {
		t.Fatalf("%s Login Disconnect = %s, error %v, want %#v", name, body, err, want)
	}
	next, err := reader.ReadPacket()
	if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("%s Login Disconnect did not close: next packet %#x, error %v", name, next.ID, err)
	}
	t.Logf("%s first Login packet %#x JSON %s then closure", name, packet.ID, body)
}
