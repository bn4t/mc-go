//go:build blackbox

package blackbox

import (
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"mc-go/internal/server"
)

const (
	ipv6PropertyPlayer   = "IPv6Property"
	ipv6PropertyPassword = "ipv6-property-fixture"
	ipv6PropertyMax      = 4
)

func TestIPv6ListenerPropertiesParity(t *testing.T) {
	jar := blackboxJar(t)
	rows := []struct {
		label string
		host  string
	}{
		{label: "bare", host: "::1"},
		{label: "bracketed", host: "[::1]"},
	}
	for _, row := range rows {
		t.Run("official/"+row.label, func(t *testing.T) {
			ports := reserveIPv6PropertyPorts(t)
			dir := t.TempDir()
			writeVanillaServerDir(t, dir, ports.game, ipv6ListenerProperties(row.host, ports), nil)
			t.Logf("loaded startup host spelling %q, TCP Play %s, TCP RCON %s, UDP Query %s", row.host, ipv6PropertyAddr(ports.game), ipv6PropertyAddr(ports.rcon), ipv6PropertyAddr(ports.query))
			say, wait := vanillaConsoleExistingAt(t, jar, ipv6PropertyAddr(ports.game), dir)
			t.Cleanup(func() {
				say("stop")
				if code := wait(); code != 0 {
					t.Errorf("official server exit %d", code)
				}
			})
			checkIPv6PropertyListeners(t, ports, row.host)
		})
	}
	for _, row := range rows {
		t.Run("mc-go/"+row.label, func(t *testing.T) {
			ports := reserveIPv6PropertyPorts(t)
			s := loadIPv6PropertyServer(t, row.host, ports)
			startIPv6PropertyGame(t, s, ipv6PropertyAddr(ports.game))
			checkIPv6PropertyListeners(t, ports, row.host)
		})
	}
}

type ipv6PropertyPorts struct {
	game, rcon, query int
}

func reserveIPv6PropertyPorts(t *testing.T) ipv6PropertyPorts {
	t.Helper()
	game, rcon := ipv6AdminLoopback(t), ipv6AdminLoopback(t)
	ports := ipv6PropertyPorts{game: game.Addr().(*net.TCPAddr).Port, rcon: rcon.Addr().(*net.TCPAddr).Port}
	for ports.query == 0 || ports.query == ports.game || ports.query == ports.rcon {
		query, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback})
		if err != nil {
			t.Fatalf("reserve IPv6 Query loopback port: %v", err)
		}
		ports.query = query.LocalAddr().(*net.UDPAddr).Port
		if err := query.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, listener := range []*net.TCPListener{game, rcon} {
		if err := listener.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return ports
}

func ipv6PropertyAddr(port int) string {
	return net.JoinHostPort("::1", strconv.Itoa(port))
}

func ipv6ListenerProperties(host string, ports ipv6PropertyPorts) map[string]string {
	return map[string]string{
		"server-ip": host, "max-players": strconv.Itoa(ipv6PropertyMax), "view-distance": "2", "simulation-distance": "2",
		"network-compression-threshold": "-1", "difficulty": "easy",
		"enable-rcon": "true", "rcon.port": strconv.Itoa(ports.rcon), "rcon.password": ipv6PropertyPassword,
		"enable-query": "true", "query.port": strconv.Itoa(ports.query),
	}
}

func loadIPv6PropertyServer(t *testing.T, host string, ports ipv6PropertyPorts) *server.Server {
	t.Helper()
	dir := t.TempDir()
	writeVanillaServerDir(t, dir, ports.game, ipv6ListenerProperties(host, ports), nil)
	props, err := server.LoadServerProperties(filepath.Join(dir, "server.properties"))
	if err != nil {
		t.Fatal(err)
	}
	if loaded := props.Get("server-ip"); loaded != host {
		t.Fatalf("loaded server-ip=%q, want %q", loaded, host)
	}
	s := server.New("")
	t.Cleanup(s.Stop)
	s.ServerDir = dir
	if err := s.ApplyProperties(props, dir, nil); err != nil {
		t.Fatal(err)
	}
	t.Logf("loaded server-ip=%q from file, game Addr=%q RconAddr=%q QueryAddr=%q", host, s.Addr, s.RconAddr, s.QueryAddr)
	return s
}

func startIPv6PropertyGame(t *testing.T, s *server.Server, addr string) {
	t.Helper()
	result := make(chan error, 1)
	go func() { result <- s.ListenAndServe() }()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-result:
			t.Fatalf("Go stopped before IPv6 Status became ready: %v", err)
		default:
		}
		if probeStatus(addr) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("Go did not return Status on %s", addr)
}

func checkIPv6PropertyListeners(t *testing.T, ports ipv6PropertyPorts, host string) {
	t.Helper()
	addr := ipv6PropertyAddr(ports.game)
	peer, phase := capacityLogin(t, addr, ipv6PropertyPlayer, "IPv6 property")
	if phase != "Play" {
		t.Fatalf("IPv6 property player entered %s, want Play", phase)
	}
	conn, ok := peer.conn.(net.Conn)
	if !ok {
		t.Fatalf("IPv6 Play connection %T did not expose socket addresses", peer.conn)
	}
	checkIPv6AdminEndpoint(t, conn, "Play")
	visibilityPing(t, peer, 71306, nil)
	t.Log("IPv6 Play echoed Ping nonce 71306")
	checkReentryStatus(t, addr, "IPv6 property admitted profile", offlineStatusSample(ipv6PropertyPlayer))
	t.Run("rcon", func(t *testing.T) { checkIPv6PropertyRCON(t, ports.rcon) })
	t.Run("query", func(t *testing.T) {
		c := dialIPv6PropertyQuery(t, ports.query)
		const ident = 0x11223344
		token, challenge := requestQueryChallenge(t, c, ident)
		basic := queryReply(t, c, queryStatPkt(0x99, token, false), 0, ident)
		full := queryReply(t, c, queryStatPkt(0x99, token, true), 0, ident)
		t.Logf("IPv6 Query challenge=%x Basic=%q Full=%q", challenge, basic, full)
		basicStats, fullStats := decodeBasicQuery(t, basic[5:]), decodeFullQuery(t, full[5:])
		for _, stats := range []queryStats{basicStats, fullStats} {
			if stats.online != 1 || stats.max != ipv6PropertyMax || stats.port != ports.game || stats.host != host {
				t.Fatalf("IPv6 Query stats=%+v, want 1/%d with host %q and game port %d", stats, ipv6PropertyMax, host, ports.game)
			}
		}
		if !slices.Equal(fullStats.names, []string{ipv6PropertyPlayer}) {
			t.Fatalf("IPv6 Query roster=%v, want [%s]", fullStats.names, ipv6PropertyPlayer)
		}
	})
}

func checkIPv6PropertyRCON(t *testing.T, port int) {
	t.Helper()
	c := rconDial(t, ipv6PropertyAddr(port), ipv6PropertyPassword)
	defer c.Close()
	checkIPv6AdminEndpoint(t, c, "RCON")
	rconSend(t, c, 21, 3, ipv6PropertyPassword)
	if id, typ, body := rconPkt(t, c); id != 21 || typ != 2 || body != "" {
		t.Fatalf("IPv6 RCON auth id=%d type=%d body=%q", id, typ, body)
	}
	t.Log("IPv6 RCON authenticated request 21 with type 2")
	checkRCONIPv4Reply(t, c, 22, "difficulty", "The difficulty is Easy")
}

func dialIPv6PropertyQuery(t *testing.T, port int) *net.UDPConn {
	t.Helper()
	c, err := net.DialUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback}, &net.UDPAddr{IP: net.IPv6loopback, Port: port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	for _, udp := range []*net.UDPAddr{c.LocalAddr().(*net.UDPAddr), c.RemoteAddr().(*net.UDPAddr)} {
		if udp.IP.To4() != nil || !udp.IP.Equal(net.IPv6loopback) || udp.Zone != "" {
			t.Fatalf("Query endpoint=%v, want IPv6 loopback", udp)
		}
	}
	t.Logf("Query actual UDP family IPv6 local=%s remote=%s", c.LocalAddr(), c.RemoteAddr())
	return c
}
