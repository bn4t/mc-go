//go:build blackbox

package blackbox

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const ipv6BanFixtureReason = "Local IPv6 address sample"

func TestIPv6PardonAddressBehavior(t *testing.T) {
	const seed = `[{"ip":"::1","created":"2026-12-03 00:00:00 +0000","source":"IPv6Fixture","expires":"forever","reason":"` + ipv6BanFixtureReason + `"},
{"ip":"127.0.0.2","created":"2026-12-03 00:00:00 +0000","source":"IPv6Fixture","expires":"forever","reason":"IPv4 control"}]` + "\n"
	for _, leg := range []string{"vanilla", "mc-go"} {
		t.Run(leg, func(t *testing.T) {
			for _, spelling := range []struct{ label, address string }{{"bare", "::1"}, {"bracketed", "[::1]"}} {
				t.Run(spelling.label, func(t *testing.T) {
					dir := t.TempDir()
					_, command, _ := startIPv6AdminBanFixture(t, leg, dir, seed)
					if reply := command("list"); !strings.HasPrefix(reply, "There are 0 of a max of 3 players online:") {
						t.Fatalf("positive RCON list control = %q", reply)
					}
					wantSeed := ipv4ReasonRecords(t, []byte(seed))
					if got := readIPv6BanFixtureRows(t, dir); !reflect.DeepEqual(got, wantSeed) {
						t.Fatalf("loaded rows = %#v, want %#v", got, wantSeed)
					}
					line := "pardon-ip " + spelling.address
					wantReply := "Unbanned IP ::1"
					if leg == "vanilla" {
						wantReply = "Expected whitespace to end one argument, but found trailing data" + line + "<--[HERE]"
					} else {
						delete(wantSeed, "::1")
					}
					requireIPv6Command(t, command, line, wantReply)
					if rows := readIPv6BanFixtureRows(t, dir); !reflect.DeepEqual(rows, wantSeed) {
						t.Fatalf("IPv6 pardon saved rows = %#v, want %#v", rows, wantSeed)
					}

					requireIPv6Command(t, command, "pardon-ip 127.0.0.2", "Unbanned IP 127.0.0.2")
					delete(wantSeed, "127.0.0.2")
					if got := readIPv6BanFixtureRows(t, dir); !reflect.DeepEqual(got, wantSeed) {
						t.Fatalf("IPv4 pardon saved rows = %#v, want %#v", got, wantSeed)
					}
				})
			}
		})
	}
}

func startIPv6AdminBanFixture(t *testing.T, leg, dir, seed string) (addr string, command func(string) string, stop func()) {
	t.Helper()
	const password = "ipv6-loopback-fixture"
	game, admin := ipv6AdminLoopback(t), ipv6AdminLoopback(t)
	addr, adminAddr := game.Addr().String(), admin.Addr().String()
	adminPort := admin.Addr().(*net.TCPAddr).Port
	if err := admin.Close(); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"ops.json": opsJSONFor("IPv6FixtureOp")}
	if seed != "" {
		files["banned-ips.json"] = seed
	}

	var closeServer func()
	if leg == "vanilla" {
		gamePort := game.Addr().(*net.TCPAddr).Port
		if err := game.Close(); err != nil {
			t.Fatal(err)
		}
		writeVanillaServerDir(t, dir, gamePort, map[string]string{
			"server-ip": "::1", "max-players": "3", "view-distance": "2", "simulation-distance": "2",
			"network-compression-threshold": "-1", "enable-rcon": "true",
			"rcon.port": strconv.Itoa(adminPort), "rcon.password": password,
		}, files)
		say, wait := vanillaConsoleExistingAt(t, blackboxJar(t), addr, dir)
		closeServer = sync.OnceFunc(func() {
			say("stop")
			if code := wait(); code != 0 {
				t.Errorf("Java stop exit %d", code)
			}
		})
	} else {
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		closeServer = startIPv6AdminBanMcGo(t, game, adminAddr, password, dir)
	}
	t.Cleanup(closeServer)
	control := rconDial(t, adminAddr, password)
	t.Cleanup(func() { _ = control.Close() })
	checkIPv6AdminEndpoint(t, control, "RCON")
	if err := control.SetDeadline(time.Now().Add(60 * time.Second)); err != nil {
		t.Fatal(err)
	}
	rconSend(t, control, 20, 3, password)
	if id, typ, body := rconPkt(t, control); id != 20 || typ != 2 || body != "" {
		t.Fatalf("RCON authentication id=%d type=%d body=%q", id, typ, body)
	}
	request := int32(20)
	command = func(line string) string {
		t.Helper()
		request++
		rconSend(t, control, request, 2, line)
		id, typ, text := rconPkt(t, control)
		if id != request || typ != 0 {
			t.Fatalf("RCON %q response id=%d type=%d text=%q", line, id, typ, text)
		}
		t.Logf("RCON %q id=%d type=%d response=%q", line, id, typ, text)
		return text
	}
	stop = func() {
		_ = control.Close()
		closeServer()
	}
	return addr, command, stop
}

func ipv6AdminLoopback(t *testing.T) *net.TCPListener {
	t.Helper()
	ln, err := net.ListenTCP("tcp6", &net.TCPAddr{IP: net.IPv6loopback})
	if err != nil {
		t.Fatalf("cannot bind IPv6 loopback: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func startIPv6AdminBanMcGo(t *testing.T, ln net.Listener, adminAddr, password, dir string) func() {
	t.Helper()
	addr := ln.Addr().String()
	s := server.New(addr)
	stop := sync.OnceFunc(func() {
		_ = ln.Close()
		s.Stop()
	})
	t.Cleanup(stop)
	s.ServerDir, s.OpsRequired = dir, true
	s.MaxPlayers, s.ViewDistance, s.SimulationDistance = 3, 2, 2
	s.NetworkCompressionThreshold = -1
	s.RconAddr, s.RconPassword = adminAddr, password
	if err := s.LoadAdminFiles(); err != nil {
		t.Fatal(err)
	}
	if err := s.InitPlugins(); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- s.Serve(ln) }()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-result:
			t.Fatalf("IPv6 server exited before readiness: %v", err)
		default:
		}
		if probeStatus(addr) {
			return stop
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("IPv6 server not ready on %s", addr)
	return stop
}

func checkIPv6AdminEndpoint(t *testing.T, conn net.Conn, phase string) {
	t.Helper()
	for _, endpoint := range []net.Addr{conn.LocalAddr(), conn.RemoteAddr()} {
		tcp, ok := endpoint.(*net.TCPAddr)
		if !ok || tcp.IP.To4() != nil || !tcp.IP.Equal(net.IPv6loopback) || tcp.Zone != "" {
			t.Fatalf("%s endpoint = %v, want IPv6 loopback", phase, endpoint)
		}
	}
	t.Logf("%s actual TCP family IPv6 local=%s remote=%s", phase, conn.LocalAddr(), conn.RemoteAddr())
}

func readIPv6BanFixtureRows(t *testing.T, dir string) map[string]map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "banned-ips.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("saved IPv6 fixture rows JSON=%q", raw)
	return ipv4ReasonRecords(t, raw)
}

func TestIPv6CanonicalBans(t *testing.T) {
	const actor = "IPv6BanActor"
	const reason = ipv6BanFixtureReason
	t.Run("name and restart", func(t *testing.T) {
		dir := t.TempDir()
		addr, command, stop := startIPv6AdminBanFixture(t, "mc-go", dir, "[]\n")
		live, refusal := ipv6AdminLogin(t, addr, actor)
		defer live.conn.Close()
		if refusal != nil {
			t.Fatalf("initial IPv6 actor Login refused: %#v", refusal)
		}
		visibilityPing(t, live, 9770, nil)
		checkReentryStatus(t, addr, "IPv6 target already in Play", offlineStatusSample(actor))
		requireIPv6Command(t, command, "ban-ip ::1 "+reason, "Invalid IP address or unknown player")
		if rows := readIPv6BanFixtureRows(t, dir); len(rows) != 0 {
			t.Fatalf("literal IPv6 ban wrote rows: %#v", rows)
		}
		requireIPv6Command(t, command, "ban-ip "+actor+" "+reason,
			"Banned IP ::1: "+reason+"This ban affects 1 player(s): "+actor)
		saved := readIPv6BanFixtureRows(t, dir)
		row := saved["::1"]
		if len(saved) != 1 || row["reason"] != reason || row["source"] != "Rcon" || row["expires"] != "forever" {
			t.Fatalf("name ban saved rows = %#v, want one bare permanent IPv6 rule", saved)
		}
		checkActiveIPv4Disconnect(t, live)
		checkIPv6BanEmptyStatus(t, addr, "before fresh Login after name ban")
		requireIPv6BanLogin(t, addr, reason)
		stop()

		addr, command, _ = startIPv6AdminBanFixture(t, "mc-go", dir, "")
		if rows := readIPv6BanFixtureRows(t, dir); !reflect.DeepEqual(rows, saved) {
			t.Fatalf("restarted IPv6 ban rows = %#v, want %#v", rows, saved)
		}
		requireIPv6BanLogin(t, addr, reason)
		requireIPv6Command(t, command, "pardon-ip ::1", "Unbanned IP ::1")
		if rows := readIPv6BanFixtureRows(t, dir); len(rows) != 0 {
			t.Fatalf("bare IPv6 pardon left rows: %#v", rows)
		}
		requireIPv6BanLogin(t, addr, nil)
	})
	t.Run("legacy bracketed aliases", func(t *testing.T) {
		const seed = `[{"ip":"[::1]","created":"2026-12-03 00:00:00 +0000","source":"LegacyFixture","expires":"forever"},
{"ip":"[0:0:0:0:0:0:0:1]","created":"2026-12-03 00:00:00 +0000","source":"LegacyFixture","expires":"forever"}]` + "\n"
		dir := t.TempDir()
		addr, command, _ := startIPv6AdminBanFixture(t, "mc-go", dir, seed)
		requireIPv6BanLogin(t, addr, map[string]any{"translate": lateBanDefaultReason})
		if got := readIPv6BanFixtureRows(t, dir); !reflect.DeepEqual(got, ipv4ReasonRecords(t, []byte(seed))) {
			t.Fatalf("reading legacy IPv6 bans changed the saved rows: %#v", got)
		}
		requireIPv6Command(t, command, "pardon-ip [::1]", "Unbanned IP ::1")
		if rows := readIPv6BanFixtureRows(t, dir); len(rows) != 0 {
			t.Fatalf("bracketed IPv6 pardon left rows: %#v", rows)
		}
		requireIPv6Command(t, command, "pardon-ip ::1", "Nothing changed. That IP isn't banned")
		requireIPv6BanLogin(t, addr, nil)
	})
}

func requireIPv6Command(t *testing.T, command func(string) string, line, want string) {
	t.Helper()
	if got := command(line); got != want {
		t.Fatalf("RCON %q = %q, want %q", line, got, want)
	}
}

func checkIPv6BanEmptyStatus(t *testing.T, addr, phase string) {
	t.Helper()
	status := waitForStatusVisibility(t, addr, func(s statusVisibilityFields) bool {
		return s.Players.Online == 0
	})
	if status.Players.Max != 3 || status.Players.Online != 0 {
		t.Fatalf("%s Status = %d/%d, want 0/3", phase, status.Players.Online, status.Players.Max)
	}
	t.Logf("%s Status 0/3", phase)
}

func requireIPv6BanLogin(t *testing.T, addr string, reasonArg any) {
	t.Helper()
	checkIPv6BanEmptyStatus(t, addr, "fresh IPv6 admission")
	peer, refusal := ipv6AdminLogin(t, addr, "IPv6BanFresh")
	defer peer.conn.Close()
	if reasonArg == nil {
		if refusal != nil {
			t.Fatalf("fresh IPv6 actor refused after pardon: %#v", refusal)
		}
		visibilityPing(t, peer, 9771, nil)
		return
	}
	want := map[string]any{"translate": "multiplayer.disconnect.banned_ip.reason", "with": []any{reasonArg}}
	if !reflect.DeepEqual(refusal, want) {
		t.Fatalf("fresh IPv6 Login refusal = %#v, want %#v", refusal, want)
	}
}

func ipv6AdminLogin(t *testing.T, addr, name string) (playSession, map[string]any) {
	t.Helper()
	conn, err := net.DialTimeout("tcp6", addr, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	checkIPv6AdminEndpoint(t, conn, name)
	if err := conn.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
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
	p, err := peer.pr.ReadPacket()
	if err != nil {
		t.Fatalf("%s first Login packet error=%v", name, err)
	}
	r := protocol.NewPacketReader(p.Data)
	if p.ID == server.IDLoginDisconnect {
		body, err := r.String()
		var reason map[string]any
		if err != nil || r.Remaining() != 0 || json.Unmarshal([]byte(body), &reason) != nil {
			t.Fatalf("%s invalid Login Disconnect raw %x error=%v", name, p.Data, err)
		}
		next, err := peer.pr.ReadPacket()
		if !errors.Is(err, io.EOF) {
			t.Fatalf("%s packet %#x after Login Disconnect, error=%v, want EOF", name, next.ID, err)
		}
		t.Logf("%s first Login Disconnect %#x JSON=%s then EOF", name, p.ID, body)
		return peer, reason
	}
	if p.ID != server.IDLoginSuccess {
		t.Fatalf("%s first Login packet %#x body %x, want Success or Disconnect", name, p.ID, p.Data)
	}
	id, idErr := r.UUID()
	gotName, nameErr := r.String()
	properties, propertyErr := r.VarInt()
	_, sessionErr := r.UUID()
	if idErr != nil || nameErr != nil || propertyErr != nil || sessionErr != nil || r.Remaining() != 0 ||
		id != offlineUUIDBlackbox(name) || gotName != name || properties != 0 {
		t.Fatalf("%s invalid Login Success body %x", name, p.Data)
	}
	t.Logf("%s first Login Success id=%#x profile=%s UUID=%s", name, p.ID, name, server.DashUUID(id))
	appearanceWrite(t, peer, server.IDLoginAcknowledged, nil)
	appearanceWrite(t, peer, server.IDConfigClientInformation, appearanceSettings(0x7f, 1))
	p, err = readCapacityConfiguration(peer, true, nil)
	if err != nil || p.ID != server.IDConfigFinish || len(p.Data) != 0 {
		t.Fatalf("%s Configuration packet %#x %x error=%v, want empty Finish", name, p.ID, p.Data, err)
	}
	appearanceWrite(t, peer, server.IDConfigFinishAck, nil)
	if readCapacityPlay(t, peer, name) == 0 {
		t.Fatalf("%s Login Success did not reach Play", name)
	}
	return peer, nil
}
