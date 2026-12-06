package blackbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestUnsolicitedCookieResponseParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()

	cookie := func(key string, size int) []byte {
		var b protocol.Buffer
		b.String(key)
		b.Bool(size >= 0)
		if size >= 0 {
			b.VarInt(int32(size))
			b.Raw(make([]byte, size))
		}
		return b.Bytes()
	}
	const unexpected = "multiplayer.disconnect.unexpected_query_response"
	const malformed = "disconnect.genericReason"
	type testCase struct {
		name string
		body []byte
		want string
	}
	absent := testCase{"absent", cookie("test:session", -1), unexpected}
	cases := []struct {
		name       string
		responseID int32
		disconnect int32
		probes     []testCase
	}{
		{"login", server.IDLoginCookieResponse, server.IDLoginDisconnect, []testCase{absent}},
		{"login_after_success", server.IDLoginCookieResponse, server.IDLoginDisconnect, []testCase{absent}},
		{"configuration", server.IDConfigCookieResponse, server.IDConfigDisconnect, []testCase{absent}},
		{"finish_configuration", server.IDConfigCookieResponse, server.IDConfigDisconnect, []testCase{absent}},
		{"play", server.IDPlayCookieResponseSB, server.IDPlayDisconnect, []testCase{
			absent,
			{"empty_payload", cookie("test:session", 0), unexpected},
			{"maximum", cookie("test:session", 5120), unexpected},
			{"over_limit", cookie("test:session", 5121), malformed},
			{"invalid_key", cookie("Test:session", -1), malformed},
			{"trailing", append(cookie("test:session", -1), 0), malformed},
		}},
	}
	for _, target := range []struct{ name, address string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					for i, probe := range tc.probes {
						t.Run(probe.name, func(t *testing.T) {
							var conn net.Conn
							var pr *protocol.Reader
							var pw *protocol.Writer
							name := "CookieWire" + strconv.Itoa(i)
							switch tc.name {
							case "login":
								conn, pr, pw = client(t, target.address)
								if err := handshake(pw, server.NextLogin); err != nil {
									t.Fatal(err)
								}
							case "login_after_success", "configuration", "finish_configuration":
								conn, pr, pw = loginStart(t, target.address, name)
								readLoginSuccess(t, pr, pw, target.name)
								if tc.name == "login_after_success" {
									break
								}
								if err := pw.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
									t.Fatal(err)
								}
								scanConfigForKnownPacks(t, target.name, pr)
								if tc.name == "finish_configuration" {
									sendKnownPacks(t, pw, "99.9-test")
									waitForCookieWirePacket(t, pr, server.IDConfigFinish)
								}
							case "play":
								conn, pr, pw = joinPlayBlackboxView(t, target.address, name, 2)
								if err := conn.SetReadDeadline(time.Now().Add(4 * time.Second)); err != nil {
									t.Fatal(err)
								}
								drainToJoin(t, target.name, pr)
							}
							defer conn.Close()
							if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
								t.Fatal(err)
							}
							if err := pw.WritePacket(tc.responseID, probe.body); err != nil {
								t.Fatal(err)
							}
							if tc.name == "login_after_success" || tc.name == "finish_configuration" {
								packet, err := pr.ReadPacket()
								if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
									t.Fatalf("expected connection close, got packet %#x (%x), %v", packet.ID, packet.Data, err)
								}
								return
							}
							p := waitForCookieWirePacket(t, pr, tc.disconnect)
							assertCookieDisconnect(t, pr, p.Data, tc.name == "login", probe.want)
						})
					}
				})
			}
		})
	}
}

func waitForCookieWirePacket(t *testing.T, r *protocol.Reader, id int32) protocol.Packet {
	t.Helper()
	for {
		packet, err := r.ReadPacket()
		if err != nil {
			t.Fatalf("waiting for packet %#x: %v", id, err)
		}
		if packet.ID == id {
			return packet
		}
	}
}

func assertCookieDisconnect(t *testing.T, reader *protocol.Reader, payload []byte, login bool, want string) {
	t.Helper()
	b := bytes.NewReader(payload)
	var reason map[string]any
	if login {
		raw, err := protocol.ReadString(b)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(raw), &reason); err != nil {
			t.Fatal(err)
		}
	} else {
		raw, err := nbt.ReadUnnamed(b)
		if err != nil {
			t.Fatal(err)
		}
		reason, _ = raw.(map[string]any)
	}
	if b.Len() != 0 || reason["translate"] != want {
		t.Fatalf("disconnect = %#v, want %q, %d leftover bytes", reason, want, b.Len())
	}
	if p, err := reader.ReadPacket(); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("want connection close after disconnect, got packet %#x, %v", p.ID, err)
	}
}
