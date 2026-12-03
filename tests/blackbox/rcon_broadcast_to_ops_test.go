//go:build blackbox

package blackbox

import (
	"bytes"
	"net"
	"path/filepath"
	"strconv"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestRCONBroadcastToOpsPropertyParity(t *testing.T) {
	const operator = "RconEchoOp"
	files := map[string]string{"ops.json": opsJSONFor(operator)}
	for _, broadcast := range []bool{true, false} {
		flag := strconv.FormatBool(broadcast)
		t.Run("broadcast="+flag, func(t *testing.T) {
			for _, vanilla := range []bool{true, false} {
				name := "mc-go"
				if vanilla {
					name = "vanilla"
				}
				t.Run(name, func(t *testing.T) {
					gamePort, rconPort := rconIPv4FixturePorts(t)
					dir := t.TempDir()
					settings := map[string]string{
						"server-ip": "127.0.0.1", "max-players": "2", "view-distance": "2", "simulation-distance": "2",
						"network-compression-threshold": "-1", "difficulty": "easy", "enable-rcon": "true",
						"rcon.port": strconv.Itoa(rconPort), "rcon.password": rconIPv4FixturePassword, "broadcast-rcon-to-ops": flag,
					}
					var addr string
					if vanilla {
						var stop func()
						addr, stop = startVanillaInDir(t, blackboxJar(t), gamePort, settings, files, dir)
						defer stop()
					} else {
						writeVanillaServerDir(t, dir, gamePort, settings, files)
						props, err := server.LoadServerProperties(filepath.Join(dir, "server.properties"))
						if err != nil {
							t.Fatal(err)
						}
						addr = startMcGoCfg(t, gamePort, func(s *server.Server) {
							s.ServerDir, s.OpsRequired = dir, true
							if err := s.ApplyProperties(props, dir, map[string]bool{"server-port": true, "level-name": true}); err != nil {
								t.Fatal(err)
							}
							if err := s.LoadAdminFiles(); err != nil {
								t.Fatal(err)
							}
						})
					}
					checkRCONBroadcastToOps(t, addr, rconPort, operator, broadcast)
				})
			}
		})
	}
}

func checkRCONBroadcastToOps(t *testing.T, addr string, port int, operator string, broadcast bool) {
	t.Helper()
	const player = "RconEchoPlayer"
	op, outcome := capacityLogin(t, addr, operator, "RCON broadcast operator")
	if outcome != "Play" {
		t.Fatalf("operator entered %s, want Play", outcome)
	}
	defer op.conn.Close()
	nonOp, outcome := capacityLogin(t, addr, player, "RCON broadcast non-operator")
	if outcome != "Play" {
		t.Fatalf("non-operator entered %s, want Play", outcome)
	}
	defer nonOp.conn.Close()
	checkReentryStatus(t, addr, "both RCON broadcast recipients admitted", offlineStatusSample(operator), offlineStatusSample(player))
	control := rconDial(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), rconIPv4FixturePassword)
	defer control.Close()
	rconSend(t, control, 61, 3, rconIPv4FixturePassword)
	if id, typ, text := rconPkt(t, control); id != 61 || typ != 2 || text != "" {
		t.Fatalf("RCON authentication reply id=%d type=%d text=%q", id, typ, text)
	}
	checkRCONIPv4Reply(t, control, 62, "difficulty", "The difficulty is Easy")
	visibilityPing(t, op, 80661, nil)
	visibilityPing(t, nonOp, 80662, nil)
	checkRCONIPv4Reply(t, control, 63, "difficulty hard", "The difficulty has been set to Hard")
	checkRCONIPv4Reply(t, control, 64, "difficulty", "The difficulty is Hard")

	opEchoes := 0
	if broadcast {
		opEchoes = 1
	}
	for _, recipient := range []struct {
		label string
		peer  playSession
		nonce int64
		want  int
	}{
		{"operator", op, 80663, opEchoes},
		{"non-operator", nonOp, 80664, 0},
	} {
		changes, echoes := 0, 0
		visibilityPing(t, recipient.peer, recipient.nonce, func(packet protocol.Packet) {
			switch packet.ID {
			case server.IDPlayDifficulty:
				if !bytes.Equal(packet.Data, []byte{server.DifficultyHard, 0}) {
					t.Fatalf("%s Change Difficulty body %x, want Hard and unlocked", recipient.label, packet.Data)
				}
				changes++
				t.Logf("%s Change Difficulty %#x body %x", recipient.label, packet.ID, packet.Data)
			case server.IDPlaySystemChatCB:
				if checkRCONDifficultyEcho(t, recipient.label, packet) {
					echoes++
				}
			}
		})
		t.Logf("%s Pong %d after RCON readback, %d difficulty updates and %d typed Rcon success echoes", recipient.label, recipient.nonce, changes, echoes)
		if changes != 1 || echoes != recipient.want {
			t.Errorf("%s received %d difficulty updates and %d Rcon echoes, want 1 update and %d echoes", recipient.label, changes, echoes, recipient.want)
		}
	}
	checkReentryStatus(t, addr, "both recipients retained after RCON command", offlineStatusSample(operator), offlineStatusSample(player))
}

func checkRCONDifficultyEcho(t *testing.T, recipient string, packet protocol.Packet) bool {
	t.Helper()
	r := bytes.NewReader(packet.Data)
	message, err := nbt.ReadUnnamed(r)
	overlay, overlayErr := r.ReadByte()
	if err != nil || overlayErr != nil || overlay > 1 || r.Len() != 0 {
		t.Fatalf("%s invalid System Chat %#x body %x", recipient, packet.ID, packet.Data)
	}
	root, _ := message.(map[string]any)
	if root["translate"] != "chat.type.admin" {
		return false
	}
	args := nbtArgs(root)
	if len(args) != 2 || componentPlain(unwrapComponentArgument(args[0])) != "Rcon" {
		t.Fatalf("%s unexpected admin feedback %#v", recipient, message)
	}
	inner, _ := unwrapComponentArgument(args[1]).(map[string]any)
	values := nbtArgs(inner)
	if overlay != 0 || root["color"] != "gray" || root["italic"] != int8(1) || inner["translate"] != "commands.difficulty.success" || len(values) != 1 {
		t.Fatalf("%s invalid typed Rcon admin feedback %#v", recipient, message)
	}
	difficulty, _ := unwrapComponentArgument(values[0]).(map[string]any)
	if difficulty["translate"] != "options.difficulty.hard" {
		t.Fatalf("%s Rcon feedback difficulty %#v", recipient, difficulty)
	}
	t.Logf("%s typed Rcon echo packet %#x body %x", recipient, packet.ID, packet.Data)
	return true
}
