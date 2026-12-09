//go:build blackbox

package blackbox

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const rconIPv4FixturePassword = "local-address-fixture"

func TestRCONActiveIPv4BanParity(t *testing.T) {
	files := map[string]string{
		"ops.json": opsJSONFor(configIPv4Operator), "banned-ips.json": "[]\n",
	}
	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		gamePort, rconPort := rconIPv4FixturePorts(t)
		dir := t.TempDir()
		addr, say, wait := vanillaConsole(t, jar, gamePort, map[string]string{
			"server-ip": "127.0.0.1", "max-players": "3", "view-distance": "2", "simulation-distance": "2",
			"network-compression-threshold": "-1", "enable-rcon": "true", "broadcast-rcon-to-ops": "true",
			"rcon.port": strconv.Itoa(rconPort), "rcon.password": rconIPv4FixturePassword,
		}, files, dir)
		checkRCONActiveIPv4Ban(t, addr, rconPort, dir)
		say("stop")
		if code := wait(); code != 0 {
			t.Fatalf("Java stop exit %d", code)
		}
	})
	t.Run("mc-go", func(t *testing.T) {
		gamePort, rconPort := rconIPv4FixturePorts(t)
		dir := t.TempDir()
		for name, contents := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		addr := startMcGoCfg(t, gamePort, func(s *server.Server) {
			s.ServerDir, s.OpsRequired = dir, true
			s.MaxPlayers, s.ViewDistance, s.SimulationDistance = 3, 2, 2
			s.NetworkCompressionThreshold = -1
			s.RconAddr = net.JoinHostPort("127.0.0.1", strconv.Itoa(rconPort))
			s.RconPassword = rconIPv4FixturePassword
			if err := s.LoadAdminFiles(); err != nil {
				t.Fatal(err)
			}
		})
		checkRCONActiveIPv4Ban(t, addr, rconPort, dir)
	})
}

func rconIPv4FixturePorts(t *testing.T) (int, int) {
	t.Helper()
	game, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	for range 10 {
		if rcon, ok := freePort(); ok && rcon != game {
			return game, rcon
		}
	}
	t.Skip("could not allocate a separate loopback RCON port")
	return 0, 0
}

func checkRCONActiveIPv4Ban(t *testing.T, addr string, rconPort int, dir string) {
	t.Helper()
	const actorName, actorHost, reason = "RconIPActor", "127.0.0.2", "Local RCON IPv4 sample"
	op := configurationIPv4Operator(t, addr)
	opRow := offlineStatusSample(configIPv4Operator)
	actor := configurationIPv4Pending(t, addr, actorHost, actorName)
	appearanceWrite(t, actor, server.IDConfigFinishAck, nil)
	if readCapacityPlay(t, actor, actorName) == 0 {
		t.Fatal("address-ban target failed active admission")
	}
	visibilityPing(t, op, 9701, nil)
	visibilityPing(t, actor, 9702, nil)
	actorRow := offlineStatusSample(actorName)
	checkReentryStatus(t, addr, "operator and actor before RCON ban", opRow, actorRow)

	control := rconDial(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(rconPort)), rconIPv4FixturePassword)
	defer control.Close()
	rconSend(t, control, 21, 3, rconIPv4FixturePassword)
	if id, typ, body := rconPkt(t, control); id != 21 || typ != 2 || body != "" {
		t.Fatalf("RCON authentication reply id=%d type=%d body=%q", id, typ, body)
	}
	command := "ban-ip " + actorHost + " " + reason
	checkRCONIPv4Reply(t, control, 22, command,
		"Banned IP "+actorHost+": "+reason+"This ban affects 1 player(s): "+actorName)
	var echoes []string
	visibilityPing(t, op, 9703, func(p protocol.Packet) {
		if p.ID != server.IDPlaySystemChatCB {
			return
		}
		r := bytes.NewReader(p.Data)
		body, err := nbt.ReadUnnamed(r)
		overlay, overlayErr := r.ReadByte()
		if err != nil || overlayErr != nil || overlay > 1 || r.Len() != 0 {
			t.Fatalf("invalid operator System Chat %#x body %x", p.ID, p.Data)
		}
		root, _ := body.(map[string]any)
		if root["translate"] != "chat.type.admin" {
			return
		}
		args := nbtArgs(root)
		if len(args) != 2 {
			t.Fatalf("invalid admin echo %#v", body)
		}
		inner, _ := unwrapComponentArgument(args[1]).(map[string]any)
		key, _ := inner["translate"].(string)
		var first, second string
		switch key {
		case "commands.banip.success":
			first, second = actorHost, reason
		case "commands.banip.info":
			first, second = "1", actorName
		default:
			return
		}
		label := componentPlain(unwrapComponentArgument(args[0]))
		innerArgs := nbtArgs(inner)
		if overlay != 0 || root["color"] != "gray" || root["italic"] != int8(1) || label != "Rcon" ||
			len(innerArgs) != 2 || componentPlain(unwrapComponentArgument(innerArgs[0])) != first ||
			componentPlain(unwrapComponentArgument(innerArgs[1])) != second {
			t.Fatalf("unexpected typed ban echo %#v", body)
		}
		echoes = append(echoes, key)
		t.Logf("operator ban echo %d packet %#x NBT %#v", len(echoes), p.ID, body)
	})
	if want := []string{"commands.banip.success", "commands.banip.info"}; !slices.Equal(echoes, want) {
		t.Fatalf("operator echoes %v, want %v", echoes, want)
	}
	checkActiveIPv4Disconnect(t, actor)
	checkReentryStatus(t, addr, "target retired after RCON ban and closure", opRow)
	checkRCONIPv4Reply(t, control, 23, "list", "There are 1 of a max of 3 players online: "+configIPv4Operator)
	body, err := os.ReadFile(filepath.Join(dir, "banned-ips.json"))
	if err != nil {
		t.Fatal(err)
	}
	rows := ipv4ReasonRecords(t, body)
	rule := rows[actorHost]
	if len(rows) != 1 || rule["source"] != "Rcon" || rule["expires"] != "forever" || rule["reason"] != reason {
		t.Fatalf("saved address ban %#v", rows)
	}
	t.Logf("saved address ban %#v", rule)
	checkOfflineIPv4LoginReason(t, addr, actorHost, "RconFreshIP", reason)
	checkReentryStatus(t, addr, "operator only after fresh Login refusal", opRow)
	visibilityPing(t, op, 9704, nil)
	_ = actor.conn.Close()
	_ = op.conn.Close()
	status := waitForStatusVisibility(t, addr, func(s statusVisibilityFields) bool { return s.Players.Online == 0 })
	if status.Players.Online != 0 || status.Players.Max != 3 {
		t.Fatalf("terminal Status = %d/%d, want 0/3", status.Players.Online, status.Players.Max)
	}
	t.Log("terminal Java Status 0/3")
}

func checkRCONIPv4Reply(t *testing.T, c net.Conn, request int32, cmd, want string) {
	t.Helper()
	checkRCONIPv4ReplyWithin(t, c, request, cmd, want, 10*time.Second)
}

func checkRCONIPv4ReplyWithin(t *testing.T, c net.Conn, request int32, cmd, want string, timeout time.Duration) {
	t.Helper()
	rconSend(t, c, request, 2, cmd)
	id, typ, text := rconPktWithin(t, c, timeout)
	if id != request || typ != 0 || text != want {
		t.Fatalf("RCON %q reply id=%d type=%d text=%q, want %q", cmd, id, typ, text, want)
	}
	t.Logf("RCON %q reply id=%d type=%d text=%q", cmd, id, typ, text)
}
