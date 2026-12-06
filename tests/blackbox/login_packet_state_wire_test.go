package blackbox

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestKnownLoginPacketStateParity(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/session/minecraft/hasJoined" && r.URL.Query().Get("username") == "KnownState" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"0000000000000000000000000000003a","properties":[]}`))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(fixture.Close)
	t.Setenv("JAVA_TOOL_OPTIONS", "-Dminecraft.api.session.host="+fixture.URL+" -Dminecraft.api.services.host="+fixture.URL+" -Dminecraft.api.profiles.host="+fixture.URL)
	targets := requireBlackboxCfg(t, map[string]string{"online-mode": "true", "enforce-secure-profile": "false"}, func(s *server.Server) {
		s.OnlineMode, s.EnforceSecureProfile = true, false
		s.HasJoinedURL = fixture.URL + "/session/minecraft/hasJoined"
	})
	defer targets.cleanup()
	var hello, query protocol.Buffer
	hello.String("KnownState")
	hello.UUID([16]byte{})
	query.VarInt(123)
	const generic = "disconnect.genericReason"
	const unexpectedQuery = "multiplayer.disconnect.unexpected_query_response"
	const queryDecode = "Internal Exception: io.netty.handler.codec.DecoderException: Failed to decode packet 'serverbound/minecraft:custom_query_answer'"
	const unexpectedAck = "Internal Exception: java.lang.IllegalStateException: Unexpected login acknowledgement packet"
	const trailingAck = "Internal Exception: io.netty.handler.codec.DecoderException: java.io.IOException: Packet login/serverbound/minecraft:login_acknowledged (ServerboundLoginAcknowledgedPacket) was larger than I expected, found 1 bytes extra whilst reading packet serverbound/minecraft:login_acknowledged"
	const pluginLimit = 1 << 20
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range []struct {
				name, phase       string
				id                int32
				body              []byte
				translate, detail string
			}{
				{"unsolicited_plugin", "hello", server.IDLoginCustomQueryAnswer, query.Bytes(), unexpectedQuery, ""},
				{"plugin_with_payload", "hello", server.IDLoginCustomQueryAnswer, append(append([]byte(nil), query.Bytes()...), make([]byte, pluginLimit)...), unexpectedQuery, ""},
				{"plugin_over_limit", "hello", server.IDLoginCustomQueryAnswer, append(append([]byte(nil), query.Bytes()...), make([]byte, pluginLimit+1)...), generic, queryDecode},
				{"plugin_truncated_transaction", "hello", server.IDLoginCustomQueryAnswer, []byte{0x80}, generic, queryDecode},
				{"unexpected_key", "hello", server.IDLoginKey, []byte{0, 0}, generic, "Internal Exception: java.lang.IllegalStateException: Unexpected key packet"},
				{"unexpected_ack", "hello", server.IDLoginAcknowledged, nil, generic, unexpectedAck},
				{"ack_with_trailing_bytes", "hello", server.IDLoginAcknowledged, []byte{1}, generic, trailingAck},
				{"plugin_before_key", "key", server.IDLoginCustomQueryAnswer, query.Bytes(), unexpectedQuery, ""},
				{"ack_before_key", "key", server.IDLoginAcknowledged, nil, generic, unexpectedAck},
				{"duplicate_hello", "key", server.IDLoginStart, hello.Bytes(), generic, "Internal Exception: java.lang.IllegalStateException: Unexpected hello packet"},
				{"plugin_before_ack", "ack", server.IDLoginCustomQueryAnswer, query.Bytes(), "", ""},
				{"key_before_ack", "ack", server.IDLoginKey, []byte{0, 0}, "", ""},
				{"hello_before_ack", "ack", server.IDLoginStart, hello.Bytes(), "", ""},
			} {
				t.Run(tc.name, func(t *testing.T) {
					var conn net.Conn
					var pr *protocol.Reader
					var pw *protocol.Writer
					if tc.phase == "ack" {
						var success protocol.Packet
						conn, pr, pw, success = openProfileLogin(t, target.addr, "KnownState", true)
						if success.ID != server.IDLoginSuccess {
							t.Fatalf("want Login Success before lifecycle check, got %#x", success.ID)
						}
					} else {
						conn, pr, pw = client(t, target.addr)
						if err := handshake(pw, server.NextLogin); err != nil {
							t.Fatal(err)
						}
						if tc.phase == "key" {
							if err := pw.WritePacket(server.IDLoginStart, hello.Bytes()); err != nil {
								t.Fatal(err)
							}
							p, err := pr.ReadPacket()
							if err != nil || p.ID != server.IDLoginEncryptionReq {
								t.Fatalf("want Encryption Request, got %#x, %v", p.ID, err)
							}
						}
					}
					defer conn.Close()
					if err := pw.WritePacket(tc.id, tc.body); err != nil {
						t.Fatal(err)
					}
					if tc.translate != "" {
						p, err := pr.ReadPacket()
						if err != nil || p.ID != server.IDLoginDisconnect {
							t.Fatalf("want Login Disconnect, got %#x, %v", p.ID, err)
						}
						r := protocol.NewPacketReader(p.Data)
						body, err := r.String()
						var reason struct {
							Translate string
							With      []string
						}
						if err != nil || r.Remaining() != 0 || json.Unmarshal([]byte(body), &reason) != nil || reason.Translate != tc.translate {
							t.Fatalf("Login Disconnect = %q, want %q", body, tc.translate)
						}
						if tc.detail != "" && (len(reason.With) != 1 || reason.With[0] != tc.detail) || tc.detail == "" && len(reason.With) != 0 {
							t.Fatalf("Login Disconnect detail = %q, want %q", reason.With, tc.detail)
						}
					}
					if p, err := pr.ReadPacket(); err == nil {
						t.Fatalf("got extra packet %#x after rejected login packet", p.ID)
					} else if e, ok := err.(net.Error); ok && e.Timeout() {
						t.Fatalf("connection stayed open after rejected login packet: %v", err)
					}
				})
			}
		})
	}
}
