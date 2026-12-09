package blackbox

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"strconv"
	"testing"
	"time"

	"mc-go/internal/server"
)

func openQuery(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, err := net.Dial("udp4", addr)
	if err != nil {
		t.Fatalf("query dial %s: %v", addr, err)
	}
	return c
}

// queryExchange uses the caller's socket so the challenge and subsequent
// stats all have the same source address and port.
func queryExchange(c net.Conn, pkt []byte) ([]byte, error) {
	if err := c.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return nil, err
	}
	if _, err := c.Write(pkt); err != nil {
		return nil, err
	}
	buf := make([]byte, 65536)
	n, err := c.Read(buf)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

func queryReply(t *testing.T, c net.Conn, request []byte, kind byte, ident uint32) []byte {
	t.Helper()
	reply, err := queryExchange(c, request)
	if err != nil {
		t.Fatalf("query request %x: %v", request, err)
	}
	if len(reply) < 6 || reply[0] != kind || binary.BigEndian.Uint32(reply[1:5]) != ident {
		t.Fatalf("query reply %x to request %x", reply, request)
	}
	return reply
}

func requestQueryChallenge(t *testing.T, c net.Conn, ident uint32) (int32, []byte) {
	t.Helper()
	request := binary.BigEndian.AppendUint32([]byte{0xfe, 0xfd, 9}, ident)
	reply := queryReply(t, c, request, 9, ident)
	if reply[len(reply)-1] != 0 {
		t.Fatalf("unterminated query challenge %x", reply)
	}
	token, err := strconv.ParseInt(string(reply[5:len(reply)-1]), 10, 32)
	if err != nil {
		t.Fatalf("query challenge token %q: %v", reply[5:], err)
	}
	return int32(token), reply
}

func queryStatPkt(sid, tok int32, full bool) []byte {
	pkt := []byte{0xfe, 0xfd, 0}
	pkt = binary.BigEndian.AppendUint32(pkt, uint32(sid))
	pkt = binary.BigEndian.AppendUint32(pkt, uint32(tok))
	if full {
		pkt = append(pkt, 0, 0, 0, 0)
	}
	return pkt
}

func freeQueryPort(t *testing.T) int {
	t.Helper()
	ln, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Skipf("loopback Query bind: %v", err)
	}
	port := ln.LocalAddr().(*net.UDPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func queryTCPPort(t *testing.T, addr string) int {
	t.Helper()
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	return queryDecimalField(t, "TCP port", port)
}

type queryStats struct {
	online, max, port int
	host              string
	names             []string
}

func queryString(t *testing.T, body *[]byte) string {
	t.Helper()
	value, tail, ok := bytes.Cut(*body, []byte{0})
	if !ok {
		t.Fatalf("unterminated Query field in %x", *body)
	}
	*body = tail
	return string(value)
}

func queryDecimalField(t *testing.T, field, value string) int {
	t.Helper()
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 {
		t.Fatalf("Query %s field %q, error %v", field, value, err)
	}
	return n
}

func decodeBasicQuery(t *testing.T, body []byte) queryStats {
	t.Helper()
	queryString(t, &body) // MOTD
	if got := queryString(t, &body); got != "SMP" {
		t.Fatalf("Basic Query game type %q, want SMP", got)
	}
	queryString(t, &body) // level name
	online := queryDecimalField(t, "Basic online", queryString(t, &body))
	maxPlayers := queryDecimalField(t, "Basic maximum", queryString(t, &body))
	if len(body) < 3 {
		t.Fatalf("Basic Query address tail %x", body)
	}
	port := binary.LittleEndian.Uint16(body[:2])
	body = body[2:]
	host := queryString(t, &body)
	if host == "" || len(body) != 0 {
		t.Fatalf("Basic Query host %q, trailing %x", host, body)
	}
	return queryStats{online: online, max: maxPlayers, port: int(port), host: host}
}

func decodeFullQuery(t *testing.T, body []byte) queryStats {
	t.Helper()
	body, ok := bytes.CutPrefix(body, []byte("splitnum\x00\x80\x00"))
	if !ok {
		t.Fatal("Full Query split header missing")
	}
	fields, roster, ok := bytes.Cut(body, []byte("\x00\x01player_\x00\x00"))
	if !ok {
		t.Fatal("Full Query player section missing")
	}
	values := make(map[string]string)
	for len(fields) > 0 {
		key := queryString(t, &fields)
		value := queryString(t, &fields)
		if _, duplicate := values[key]; key == "" || duplicate {
			t.Fatalf("unexpected Full Query field %q", key)
		}
		values[key] = value
	}
	stats := queryStats{
		online: queryDecimalField(t, "Full numplayers", values["numplayers"]),
		max:    queryDecimalField(t, "Full maxplayers", values["maxplayers"]),
		port:   queryDecimalField(t, "Full hostport", values["hostport"]),
		host:   values["hostip"],
	}
	for {
		name := queryString(t, &roster)
		if name == "" {
			break
		}
		stats.names = append(stats.names, name)
	}
	if len(roster) != 0 {
		t.Fatalf("Full Query roster trailing bytes %x", roster)
	}
	return stats
}

// maskQueryPort normalizes the port for the byte-for-byte comparisons
// after the original port was decoded and checked.
func maskQueryPort(b []byte, full bool) []byte {
	out := append([]byte(nil), b...)
	if full {
		start := bytes.Index(out, []byte("hostport\x00")) + len("hostport\x00")
		end := start + bytes.IndexByte(out[start:], 0)
		return append(append(out[:start], 'P'), out[end:]...)
	}
	start := len(out) - len("127.0.0.1\x00") - 2
	out[start], out[start+1] = 'P', 'P'
	return out
}

// TestQueryParity exercises the standard challenge and stat exchanges,
// padding fallback, and existing rejection cases on both endpoints.
func TestQueryParity(t *testing.T) {
	vQPort, mQPort := freeQueryPort(t), freeQueryPort(t)
	for mQPort == vQPort {
		mQPort = freeQueryPort(t)
	}
	const motd = "A Minecraft Server"
	targets := requireBlackboxFiles(t,
		map[string]string{
			"server-ip":    "127.0.0.1",
			"enable-query": "true",
			"query.port":   strconv.Itoa(vQPort),
			"motd":         motd,
		},
		nil,
		func(s *server.Server) {
			s.EnableQuery = true
			s.QueryAddr = fmt.Sprintf("127.0.0.1:%d", mQPort)
			s.MOTD = motd
		})
	defer targets.cleanup()

	vAddr, mAddr := fmt.Sprintf("127.0.0.1:%d", vQPort), fmt.Sprintf("127.0.0.1:%d", mQPort)
	t.Run("valid", func(t *testing.T) {
		const ident = 0x11223344
		getStats := func(addr, tcpAddr string) (basic, full []byte) {
			t.Helper()
			c := openQuery(t, addr)
			defer c.Close()
			token, _ := requestQueryChallenge(t, c, ident)
			// Stat replies retain the handshake ident despite the request ident.
			basic = queryReply(t, c, queryStatPkt(0x99, token, false), 0, ident)
			full = queryReply(t, c, queryStatPkt(0x99, token, true), 0, ident)
			wantPort := queryTCPPort(t, tcpAddr)
			basicStats, fullStats := decodeBasicQuery(t, basic[5:]), decodeFullQuery(t, full[5:])
			if basicStats.port != wantPort || fullStats.port != wantPort {
				t.Fatalf("Query TCP ports Basic=%d Full=%d want=%d", basicStats.port, fullStats.port, wantPort)
			}
			// A request with eight padding bytes falls back to Basic.
			padded := append(queryStatPkt(0x99, token, true), 0, 0, 0, 0)
			if got := queryReply(t, c, padded, 0, ident); !bytes.Equal(got, basic) {
				t.Fatalf("pad-8 stat %x, want Basic %x", got, basic)
			}
			t.Logf("Query endpoint=%s Basic=%+v Full=%+v", addr, basicStats, fullStats)
			return basic, full
		}
		vBasic, vFull := getStats(vAddr, targets.vanilla)
		mBasic, mFull := getStats(mAddr, targets.mcgo)
		if want, got := maskQueryPort(vBasic, false), maskQueryPort(mBasic, false); !bytes.Equal(want, got) {
			t.Errorf("basic stat:\n  vanilla %q\n  mc-go   %q", want, got)
		}
		if want, got := maskQueryPort(vFull, true), maskQueryPort(mFull, true); !bytes.Equal(want, got) {
			t.Errorf("full stat:\n  vanilla %q\n  mc-go   %q", want, got)
		}
	})
	t.Run("drops", func(t *testing.T) {
		for _, addr := range []string{vAddr, mAddr} {
			c := openQuery(t, addr)
			defer c.Close()
			if r, _ := queryExchange(c, queryStatPkt(0x99, 1, false)); r != nil {
				t.Errorf("%s answered a bad token: %x", addr, r)
			}
			if r, _ := queryExchange(c, []byte{1, 2, 3, 4}); r != nil {
				t.Errorf("%s answered garbage: %x", addr, r)
			}
		}
	})
}

func TestQueryFullCacheParity(t *testing.T) {
	vQPort, mQPort := freeQueryPort(t), freeQueryPort(t)
	for mQPort == vQPort {
		mQPort = freeQueryPort(t)
	}
	queryAddr := func(port int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) }
	targets := requireBlackboxCfg(t, map[string]string{
		"enable-query": "true", "query.port": strconv.Itoa(vQPort),
		"view-distance": "2", "simulation-distance": "2", "max-players": "3",
	}, func(s *server.Server) {
		s.EnableQuery, s.QueryAddr = true, queryAddr(mQPort)
		s.ViewDistance, s.SimulationDistance, s.MaxPlayers = 2, 2, 3
	})
	defer targets.cleanup()

	for _, endpoint := range []struct {
		name, play string
		queryPort  int
	}{
		{"vanilla", targets.vanilla, vQPort},
		{"mc-go", targets.mcgo, mQPort},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			const name = "QueryCachePlayer"
			const firstID, secondID = 0x51434131, 0x51434132
			peer := openStatusPlayer(t, endpoint.play, name)
			port := queryTCPPort(t, endpoint.play)
			first := openQuery(t, queryAddr(endpoint.queryPort))
			defer first.Close()
			second := openQuery(t, queryAddr(endpoint.queryPort))
			defer second.Close()
			firstToken, _ := requestQueryChallenge(t, first, firstID)
			secondToken, _ := requestQueryChallenge(t, second, secondID)
			basic := func() int {
				p := queryReply(t, second, queryStatPkt(0x99, secondToken, false), 0, secondID)
				stats := decodeBasicQuery(t, p[5:])
				if stats.max != 3 || stats.port != port {
					t.Fatalf("Basic Query fields %+v, want maximum 3 and TCP port %d", stats, port)
				}
				return stats.online
			}
			if got := basic(); got != 1 {
				t.Fatalf("initial Basic Query count %d, want 1", got)
			}
			firstSent := time.Now()
			initial := queryReply(t, first, queryStatPkt(0x99, firstToken, true), 0, firstID)
			firstReceived := time.Now()
			before := decodeFullQuery(t, initial[5:])
			if before.online != 1 || before.max != 3 || before.port != port || len(before.names) != 1 || before.names[0] != name {
				t.Fatalf("initial Full Query fields %+v, want one %s, maximum 3 and TCP port %d", before, name, port)
			}
			if err := peer.Close(); err != nil {
				t.Fatal(err)
			}
			for count := basic(); count != 0; count = basic() {
				if time.Since(firstSent) > 3*time.Second {
					t.Fatalf("Basic Query still reports %d after player closed", count)
				}
				time.Sleep(25 * time.Millisecond)
			}
			t.Logf("Basic Query witnessed retirement after %s", time.Since(firstSent))

			// Read well inside the window, close enough to its end to detect
			// a cache that incorrectly extends the deadline on each hit.
			time.Sleep(time.Until(firstReceived.Add(3 * time.Second)))
			hitSent := time.Now()
			cached := queryReply(t, second, queryStatPkt(0x99, secondToken, true), 0, secondID)
			hitAge := time.Since(firstSent)
			if hitAge >= 5*time.Second {
				t.Fatalf("cached response missed the five-second fixture window at %s", hitAge)
			}
			cachedStats := decodeFullQuery(t, cached[5:])
			t.Logf("Full Query at %s before refresh: %+v", hitAge, cachedStats)
			if !bytes.Equal(initial[5:], cached[5:]) {
				t.Errorf("Full Query changed the cached body after retirement: initial %+v, got %+v", before, cachedStats)
			}

			time.Sleep(time.Until(firstReceived.Add(5500 * time.Millisecond)))
			refreshed := queryReply(t, first, queryStatPkt(0x99, firstToken, true), 0, firstID)
			if time.Since(hitSent) >= 5*time.Second {
				t.Fatal("refresh response arrived too late to rule out a sliding expiration")
			}
			after := decodeFullQuery(t, refreshed[5:])
			t.Logf("Full Query at %s after refresh: %+v", time.Since(firstSent), after)
			if after.online != 0 || after.max != 3 || after.port != port || len(after.names) != 0 {
				t.Fatalf("Full Query did not refresh the empty roster: %+v", after)
			}
		})
	}
}
