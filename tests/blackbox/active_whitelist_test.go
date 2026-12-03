//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJavaActiveWhitelistParity(t *testing.T) {
	const operator = "ActiveWhiteOp"
	const additionalOperator = "ActiveWhiteOps"
	const listed = "ActiveWhiteList"
	const unlisted = "ActiveWhiteAny"
	opProfile := offlineStatusSample(operator)
	additionalOpProfile := offlineStatusSample(additionalOperator)
	listedProfile := offlineStatusSample(listed)
	encode := func(value any) string {
		t.Helper()
		body, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	files := map[string]string{
		"ops.json": encode([]playerLimitOperator{
			{Name: operator, UUID: opProfile.ID, Level: 4},
			{Name: additionalOperator, UUID: additionalOpProfile.ID, Level: 4},
		}),
		"whitelist.json": encode([]map[string]string{
			{"uuid": opProfile.ID, "name": operator},
			{"uuid": listedProfile.ID, "name": listed},
		}),
	}
	reloadContents := encode([]map[string]string{{"uuid": opProfile.ID, "name": operator}})
	jar := blackboxJar(t)
	for _, enforce := range []bool{true, false} {
		flag := strconv.FormatBool(enforce)
		t.Run("enforce="+flag, func(t *testing.T) {
			for _, vanilla := range []bool{true, false} {
				name := "mc-go"
				if vanilla {
					name = "official"
				}
				t.Run(name, func(t *testing.T) {
					port, ok := freePort()
					if !ok {
						t.Skip("loopback binds blocked in this environment")
					}
					dir := t.TempDir()
					var addr string
					if vanilla {
						addr, _, _ = vanillaConsole(t, jar, port, map[string]string{
							"enforce-whitelist": flag, "white-list": "false",
							"max-players": "3", "view-distance": "2", "simulation-distance": "2",
							"network-compression-threshold": "-1",
						}, files, dir)
					} else {
						addr = startMcGoCfg(t, port, activeWhitelistConfig(t, dir, flag, files))
					}
					op := activeWhitelistPlayer(t, addr, operator)
					actor := activeWhitelistPlayer(t, addr, unlisted)
					unlistedOp := activeWhitelistPlayer(t, addr, additionalOperator)
					checkReentryStatus(t, addr, "before enabling", opProfile, offlineStatusSample(unlisted), additionalOpProfile)
					checkInvalidActiveWhitelistCommand(t, op, "whitelist on extra")
					visibilityPing(t, actor, 9303, nil)
					checkAdminCommandReply(t, op, "whitelist on", "commands.whitelist.enabled")
					checkActiveWhitelistOutcome(t, actor, "enabled while unlisted", enforce)
					checkActiveWhitelistOutcome(t, unlistedOp, "enabled with unlisted operator", enforce)
					actor.conn.Close()
					unlistedOp.conn.Close()
					checkReentryStatus(t, addr, "after unlisted departure", opProfile)
					unlistedOp = activeWhitelistPlayer(t, addr, additionalOperator)
					checkReentryStatus(t, addr, "fresh operator admission", opProfile, additionalOpProfile)
					unlistedOp.conn.Close()
					checkReentryStatus(t, addr, "after fresh operator departure", opProfile)
					actor = activeWhitelistPlayer(t, addr, listed)
					checkReentryStatus(t, addr, "before removal", opProfile, listedProfile)
					checkInvalidActiveWhitelistCommand(t, op, "whitelist remove "+listed+" extra")
					visibilityPing(t, actor, 9304, nil)
					checkAdminCommandReply(t, op, "whitelist remove "+listed, "commands.whitelist.remove.success", listed)
					if !checkActiveWhitelistOutcome(t, actor, "removed while active", enforce) {
						checkReentryStatus(t, addr, "removed retained", opProfile, listedProfile)
					}
					actor.conn.Close()
					checkReentryStatus(t, addr, "after removed departure", opProfile)
					checkAdminCommandReply(t, op, "whitelist add "+listed, "commands.whitelist.add.success", listed)
					actor = activeWhitelistPlayer(t, addr, listed)
					checkReentryStatus(t, addr, "before reload", opProfile, listedProfile)
					if err := os.WriteFile(filepath.Join(dir, "whitelist.json"), []byte(reloadContents), 0o600); err != nil {
						t.Fatal(err)
					}
					checkInvalidActiveWhitelistCommand(t, op, "whitelist reload extra")
					visibilityPing(t, actor, 9305, nil)
					checkAdminCommandReply(t, op, "whitelist reload", "commands.whitelist.reloaded")
					if !checkActiveWhitelistOutcome(t, actor, "removed by reload", enforce) {
						checkReentryStatus(t, addr, "reload retained", opProfile, listedProfile)
					}
					actor.conn.Close()
					checkReentryStatus(t, addr, "after reload departure", opProfile)
					checkAdminCommandReply(t, op, "whitelist remove "+operator, "commands.whitelist.remove.success", operator)
					if !checkActiveWhitelistOutcome(t, op, "operator removed while active", enforce) {
						checkReentryStatus(t, addr, "operator retained", opProfile)
					}
				})
			}
		})
	}
}

func activeWhitelistConfig(t *testing.T, dir, enforce string, files map[string]string) func(*server.Server) {
	t.Helper()
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	settings := "online-mode=false\nlevel-type=minecraft:flat\nwhite-list=false\nmax-players=3\n" +
		"view-distance=2\nsimulation-distance=2\nnetwork-compression-threshold=-1\nenforce-whitelist=" + enforce + "\n"
	path := filepath.Join(dir, "server.properties")
	if err := os.WriteFile(path, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	props, err := server.LoadServerProperties(path)
	if err != nil {
		t.Fatal(err)
	}
	return func(s *server.Server) {
		s.ServerDir, s.OpsRequired = dir, true
		if err := s.ApplyProperties(props, dir, map[string]bool{"server-port": true, "level-name": true}); err != nil {
			t.Fatal(err)
		}
		if err := s.LoadAdminFiles(); err != nil {
			t.Fatal(err)
		}
	}
}

func activeWhitelistPlayer(t *testing.T, addr, name string) playSession {
	t.Helper()
	peer, outcome := capacityLogin(t, addr, name, "active whitelist")
	if outcome != "Play" {
		t.Fatalf("%s ended in %s, want Play", name, outcome)
	}
	visibilityPing(t, peer, 9300, nil)
	return peer
}

func checkInvalidActiveWhitelistCommand(t *testing.T, op playSession, command string) {
	t.Helper()
	sendCommand(t, op.pw, command)
	appearanceReadUntil(t, op, func(packet protocol.Packet) bool {
		if packet.ID != server.IDPlaySystemChatCB {
			return false
		}
		r := bytes.NewReader(packet.Data)
		body, err := nbt.ReadUnnamed(r)
		component, _ := body.(map[string]any)
		extra, _ := component["extra"].(nbt.List)
		if err != nil || len(extra.Items) != 1 {
			return false
		}
		message, _ := extra.Items[0].(map[string]any)
		if message["translate"] != "command.unknown.argument" {
			return false
		}
		overlay, err := r.ReadByte()
		if err != nil || overlay != 0 || r.Len() != 0 || component["color"] != "red" {
			t.Fatalf("%s invalid command error body %x", command, packet.Data)
		}
		t.Logf("%s received command.unknown.argument", command)
		return true
	})
}

func checkActiveWhitelistOutcome(t *testing.T, peer playSession, phase string, kick bool) bool {
	t.Helper()
	var ping protocol.Buffer
	ping.Long(9301)
	if err := peer.conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	writeErr := peer.pw.WritePacket(server.IDPlayPingRequestSB, ping.Bytes())
	var sawPong bool
	for {
		packet, err := peer.pr.ReadPacket()
		if err != nil {
			var networkError net.Error
			if kick && sawPong && errors.As(err, &networkError) && networkError.Timeout() {
				t.Errorf("%s received Pong and remained connected, want whitelist disconnect", phase)
				return false
			}
			t.Fatalf("%s read error %v, Ping write error %v", phase, err, writeErr)
		}
		switch packet.ID {
		case server.IDPlayDisconnect:
			checkHeldWhitelistDisconnect(t, peer, packet, false)
			t.Logf("%s Play Disconnect %x and closure", phase, packet.Data)
			if !kick {
				t.Errorf("%s disconnected, want active player", phase)
			}
			return true
		case server.IDPlayPongResponseCB:
			if !bytes.Equal(packet.Data, ping.Bytes()) {
				t.Fatalf("%s unexpected Pong body %x", phase, packet.Data)
			}
			t.Logf("%s still active with Pong %x", phase, packet.Data)
			sawPong = true
			if !kick {
				return false
			}
		default:
			if !kick {
				answerLiveness(t, peer, packet)
			}
		}
	}
}
