//go:build blackbox

package blackbox

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const (
	configIPv4Operator = "ConfigIPBanOp"
	configIPv4Reason   = "Configuration address ban"
	configIPv4Key      = "multiplayer.disconnect.banned_ip.reason"
)

func TestInitialConfigurationIPv4BanParity(t *testing.T) {
	runJavaWhitelistFixture(t, map[string]string{"ops.json": opsJSONFor(configIPv4Operator)}, func(t *testing.T, addr, dir string) {
		op := configurationIPv4Operator(t, addr)
		defer op.conn.Close()
		opRow := offlineStatusSample(configIPv4Operator)
		for _, tc := range []struct {
			label, name, host string
			banned            bool
			custom            string
		}{
			{"unbanned", "ConfigIPAllowed", "127.0.0.2", false, ""},
			{"custom", "ConfigIPCustom", "127.0.0.2", true, configIPv4Reason},
			{"default", "ConfigIPDefault", "127.0.0.3", true, ""},
		} {
			t.Run(tc.label, func(t *testing.T) {
				checkConfigurationIPv4Spare(t, addr, opRow)
				actor := configurationIPv4Pending(t, addr, tc.host, tc.name)
				defer actor.conn.Close()
				pending := readPendingBanFrame(actor)
				var want nbt.List
				if tc.banned {
					want = addConfigurationIPv4Ban(t, op, dir, tc.host, tc.custom)
					visibilityPing(t, op, 9611, nil)
					checkConfigurationIPv4Spare(t, addr, opRow)
				}
				joined := checkConfigurationIPv4Finish(t, actor, pending, want)
				if joined {
					checkReentryStatus(t, addr, "initial Finish Join/Pong", opRow, offlineStatusSample(tc.name))
				}
				_ = actor.conn.Close()
				checkConfigurationIPv4Spare(t, addr, opRow)
				if tc.banned {
					checkOfflineIPv4LoginReason(t, addr, tc.host, tc.name, want.Items[0])
				}
			})
		}
		visibilityPing(t, op, 9612, nil)
	})
}

func TestHeldConfigurationIPv4BanParity(t *testing.T) {
	files := map[string]string{"ops.json": opsJSONFor(configIPv4Operator)}
	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		t.Setenv("JAVA_TOOL_OPTIONS", strings.TrimSpace(os.Getenv("JAVA_TOOL_OPTIONS")+" -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true"))
		dir := t.TempDir()
		addr, console, _ := vanillaConsole(t, jar, expiryPort(t), map[string]string{
			"max-players": "2", "view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
		}, files, dir)
		checkHeldConfigurationIPv4Bans(t, addr, dir, func(name string) {
			console("debugconfig config " + name)
		}, func(uuid [16]byte) {
			console("debugconfig unconfig " + server.DashUUID(uuid))
		})
	})
	t.Run("mc-go", func(t *testing.T) {
		dir := t.TempDir()
		for name, contents := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		var backend *server.Server
		addr := startMcGoCfg(t, expiryPort(t), func(s *server.Server) {
			backend = s
			s.ServerDir, s.OpsRequired = dir, true
			s.MaxPlayers, s.ViewDistance, s.SimulationDistance = 2, 2, 2
			s.NetworkCompressionThreshold = -1
			s.KeepAliveEvery = 2 * time.Second
			if err := s.LoadAdminFiles(); err != nil {
				t.Fatal(err)
			}
		})
		checkHeldConfigurationIPv4Bans(t, addr, dir, func(name string) {
			if !backend.BeginJavaReconfiguration(name) {
				t.Fatalf("Go declined the Configuration hold for %s", name)
			}
		}, func(uuid [16]byte) {
			if !backend.FinishJavaReconfiguration(uuid) {
				t.Fatalf("Go declined Configuration return for %s", server.DashUUID(uuid))
			}
		})
	})
}

func checkHeldConfigurationIPv4Bans(t *testing.T, addr, dir string, begin func(string), finish func([16]byte)) {
	t.Helper()
	const actorName, host = "HeldConfigIPBan", "127.0.0.2"
	op := configurationIPv4Operator(t, addr)
	defer op.conn.Close()
	opRow, actorRow := offlineStatusSample(configIPv4Operator), offlineStatusSample(actorName)
	for _, label := range []string{"unbanned", "custom"} {
		t.Run(label, func(t *testing.T) {
			actor := configurationIPv4Pending(t, addr, host, actorName)
			defer actor.conn.Close()
			appearanceWrite(t, actor, server.IDConfigFinishAck, nil)
			if readCapacityPlay(t, actor, "actor initial admission") == 0 {
				t.Fatal("actor did not enter initial Play")
			}
			visibilityPing(t, actor, 9620, nil)
			checkReentryStatus(t, addr, "pre-hold", opRow, actorRow)
			visibilityPing(t, op, 9623, nil)
			begin(actorName)
			appearanceReadUntil(t, actor, func(p protocol.Packet) bool {
				if p.ID != server.IDPlayStartConfiguration {
					return false
				}
				if len(p.Data) != 0 {
					t.Fatalf("Start Configuration body %x, want empty", p.Data)
				}
				return true
			})
			appearanceWrite(t, actor, server.IDPlayConfigurationAcknowledgedSB, nil)
			keepAlive, done := make(chan struct{}, 1), make(chan pendingBanFrame, 1)
			go func() {
				p, err := readCapacityConfiguration(actor, false, keepAlive)
				done <- pendingBanFrame{packet: p, err: err}
			}()
			waitHeldProfileBanKeepalive(t, "acknowledged hold", keepAlive, done)
			visibilityPing(t, op, 9624, nil)
			checkConfigurationIPv4Spare(t, addr, opRow)
			var want nbt.List
			if label == "custom" {
				want = addConfigurationIPv4Ban(t, op, dir, host, configIPv4Reason)
				visibilityPing(t, op, 9621, nil)
				checkConfigurationIPv4Spare(t, addr, opRow)
				select {
				case <-keepAlive:
				default:
				}
				waitHeldProfileBanKeepalive(t, "after IP ban and before Finish", keepAlive, done)
				visibilityPing(t, op, 9625, nil)
			}
			finish(offlineUUIDBlackbox(actorName))
			frame := <-done
			if frame.err != nil || frame.packet.ID != server.IDConfigFinish || len(frame.packet.Data) != 0 {
				t.Fatalf("requested Finish %#x %x error=%v, want empty Finish", frame.packet.ID, frame.packet.Data, frame.err)
			}
			t.Log("received empty held Finish Configuration")
			joined := checkConfigurationIPv4Finish(t, actor, readPendingBanFrame(actor), want)
			if joined {
				checkReentryStatus(t, addr, "held Finish Join/Pong", opRow, actorRow)
			}
			_ = actor.conn.Close()
			checkConfigurationIPv4Spare(t, addr, opRow)
			visibilityPing(t, op, 9626, nil)
			if label == "custom" {
				checkOfflineIPv4LoginReason(t, addr, host, actorName, want.Items[0])
			}
		})
	}
	visibilityPing(t, op, 9622, nil)
}

func configurationIPv4Operator(t *testing.T, addr string) playSession {
	t.Helper()
	op, outcome := capacityLogin(t, addr, configIPv4Operator, "address ban operator")
	if outcome != "Play" {
		t.Fatalf("operator outcome %s, want Play", outcome)
	}
	t.Cleanup(func() { _ = op.conn.Close() })
	socket, ok := op.conn.(net.Conn)
	if !ok {
		t.Fatalf("operator connection %T does not expose its local address", op.conn)
	}
	if local, ok := socket.LocalAddr().(*net.TCPAddr); !ok || !local.IP.Equal(net.IPv4(127, 0, 0, 1)) {
		t.Fatalf("operator local socket %v, want 127.0.0.1", socket.LocalAddr())
	}
	if err := op.conn.SetDeadline(time.Now().Add(150 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return op
}

func checkConfigurationIPv4Spare(t *testing.T, addr string, op statusSampleJSON) {
	t.Helper()
	checkReentryStatus(t, addr, "operator only, spare capacity", op)
	if status := fetchStatus(t, addr); status.Players.Online != 1 || status.Players.Max != 2 {
		t.Fatalf("Status capacity = %d/%d, want 1/2", status.Players.Online, status.Players.Max)
	}
}

func configurationIPv4Pending(t *testing.T, addr, host, name string) playSession {
	t.Helper()
	source := net.ParseIP(host)
	dialer := net.Dialer{Timeout: 10 * time.Second, LocalAddr: &net.TCPAddr{IP: source}}
	conn, err := dialer.Dial("tcp4", addr)
	if err != nil {
		t.Fatalf("%s dial from %s: %v", name, source, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if local, ok := conn.LocalAddr().(*net.TCPAddr); !ok || !local.IP.Equal(source) {
		t.Fatalf("%s local socket %v, want %s", name, conn.LocalAddr(), source)
	}
	if err := conn.SetDeadline(time.Now().Add(100 * time.Second)); err != nil {
		t.Fatal(err)
	}
	peer := playSession{conn: conn, pr: protocol.NewReader(conn), pw: protocol.NewWriter(conn)}
	if err := handshake(peer.pw, server.NextLogin); err != nil {
		t.Fatal(err)
	}
	var login protocol.Buffer
	login.String(name)
	login.UUID(offlineUUIDBlackbox(name))
	appearanceWrite(t, peer, server.IDLoginStart, login.Bytes())
	uuid, gotName := readLoginSuccess(t, peer.pr, peer.pw, name)
	if gotName != name || uuid != offlineUUIDBlackbox(name) {
		t.Fatalf("Login Success identity %s %x, want %s", gotName, uuid, name)
	}
	appearanceWrite(t, peer, server.IDLoginAcknowledged, nil)
	appearanceWrite(t, peer, server.IDConfigClientInformation, appearanceSettings(0x7f, 1))
	finish, err := readCapacityConfiguration(peer, true, nil)
	if err != nil || finish.ID != server.IDConfigFinish || len(finish.Data) != 0 {
		t.Fatalf("initial Configuration receipt %#x %x error=%v, want empty Finish", finish.ID, finish.Data, err)
	}
	t.Logf("%s source %s Login Success %s and empty Finish Configuration, ACK withheld", name, source, server.DashUUID(uuid))
	return peer
}

func addConfigurationIPv4Ban(t *testing.T, op playSession, dir, host, custom string) nbt.List {
	t.Helper()
	command, receipt := "ban-ip "+host, lateBanDefaultReason
	args := nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"translate": lateBanDefaultReason}}}
	if custom != "" {
		command, receipt = command+" "+custom, custom
		args = nbt.List{Elem: nbt.TagString, Items: []any{custom}}
	}
	checkAdminCommandReply(t, op, command, "commands.banip.success", host, receipt)
	body, err := os.ReadFile(filepath.Join(dir, "banned-ips.json"))
	if err != nil {
		t.Fatal(err)
	}
	row := ipv4ReasonRecords(t, body)[host]
	reason, present := row["reason"]
	if row["source"] != configIPv4Operator || row["expires"] != "forever" || reason != custom || present != (custom != "") {
		t.Fatalf("persisted IPv4 ban for %s = %#v", host, row)
	}
	t.Logf("persisted IPv4 ban for %s = %#v", host, row)
	return args
}

func checkConfigurationIPv4Finish(t *testing.T, peer playSession, pending <-chan pendingBanFrame, want nbt.List) bool {
	t.Helper()
	select {
	case frame := <-pending:
		t.Fatalf("packet %#x %x before Finish ACK, error=%v", frame.packet.ID, frame.packet.Data, frame.err)
	default:
	}
	appearanceWrite(t, peer, server.IDConfigFinishAck, nil)
	frame := <-pending
	if frame.err != nil {
		t.Fatalf("first packet after empty Finish ACK %#x, error=%v", frame.packet.ID, frame.err)
	}
	packet := frame.packet
	switch packet.ID {
	case server.IDPlayJoinGame:
		id, err := protocol.NewPacketReader(packet.Data).Int()
		if err != nil || id <= 0 {
			t.Fatalf("invalid Join Game %#x body %x, error=%v", packet.ID, packet.Data, err)
		}
		visibilityPing(t, peer, 9630, nil)
		t.Logf("first packet after empty Finish ACK %#x Join Game entity %d and matching Play Pong", packet.ID, id)
		if want.Items != nil {
			t.Errorf("address-banned peer joined after Finish ACK, want Play Disconnect with %#v", want)
		}
		return true
	case server.IDPlayDisconnect:
		r := bytes.NewReader(packet.Data)
		reason, err := nbt.ReadUnnamed(r)
		if err != nil || r.Len() != 0 {
			t.Fatalf("invalid Play Disconnect %#x body %x, error=%v", packet.ID, packet.Data, err)
		}
		next, err := peer.pr.ReadPacket()
		if !errors.Is(err, io.EOF) {
			t.Fatalf("after Play Disconnect packet %#x, error=%v, want EOF", next.ID, err)
		}
		t.Logf("first packet after empty Finish ACK %#x typed Play Disconnect %#v raw %x then EOF", packet.ID, reason, packet.Data)
		if want.Items == nil || !reflect.DeepEqual(reason, map[string]any{"translate": configIPv4Key, "with": want}) {
			t.Errorf("unexpected Play Disconnect %#v, want arguments %#v", reason, want)
		}
	default:
		t.Fatalf("first packet after empty Finish ACK %#x body %x, want Join Game or Play Disconnect", packet.ID, packet.Data)
	}
	return false
}
