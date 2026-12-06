package blackbox

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestMalformedEncryptedLoginParity(t *testing.T) {
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(service.Close)
	t.Setenv("JAVA_TOOL_OPTIONS", "-Dminecraft.api.session.host="+service.URL+" -Dminecraft.api.services.host="+service.URL+" -Dminecraft.api.profiles.host="+service.URL)
	targets := requireBlackboxCfg(t, map[string]string{"online-mode": "true", "enforce-secure-profile": "false"}, func(s *server.Server) {
		s.OnlineMode, s.EnforceSecureProfile = true, false
		s.HasJoinedURL = service.URL + "/session/minecraft/hasJoined"
	})
	defer targets.cleanup()
	const (
		helloDecode   = "Internal Exception: io.netty.handler.codec.DecoderException: Failed to decode packet 'serverbound/minecraft:hello'"
		keyDecode     = "Internal Exception: io.netty.handler.codec.DecoderException: Failed to decode packet 'serverbound/minecraft:key'"
		invalidName   = "Internal Exception: java.lang.IllegalStateException: Invalid characters in username"
		invalidKey    = "Internal Exception: java.lang.IllegalStateException: Protocol error"
		trailingHello = "Internal Exception: io.netty.handler.codec.DecoderException: java.io.IOException: Packet login/serverbound/minecraft:hello (ServerboundHelloPacket) was larger than I expected, found 1 bytes extra whilst reading packet serverbound/minecraft:hello"
		trailingKey   = "Internal Exception: io.netty.handler.codec.DecoderException: java.io.IOException: Packet login/serverbound/minecraft:key (ServerboundKeyPacket) was larger than I expected, found 1 bytes extra whilst reading packet serverbound/minecraft:key"
	)
	expect := func(t *testing.T, pr *protocol.Reader, detail string) protocol.Packet {
		t.Helper()
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		if detail == "" {
			if p.ID != server.IDLoginEncryptionReq {
				t.Fatalf("want Encryption Request, got %#x %x", p.ID, p.Data)
			}
			return p
		}
		if p.ID != server.IDLoginDisconnect {
			t.Fatalf("want Login Disconnect, got %#x %x", p.ID, p.Data)
		}
		r := protocol.NewPacketReader(p.Data)
		body, err := r.String()
		var reason struct {
			Translate string
			With      []string
		}
		if err != nil || r.Remaining() != 0 || json.Unmarshal([]byte(body), &reason) != nil ||
			reason.Translate != "disconnect.genericReason" || len(reason.With) != 1 || reason.With[0] != detail {
			t.Fatalf("Login Disconnect = %q, want %q", body, detail)
		}
		if next, err := pr.ReadPacket(); err == nil {
			t.Fatalf("packet %#x followed Login Disconnect", next.ID)
		} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
			t.Fatalf("connection stayed open after Login Disconnect: %v", err)
		}
		return p
	}
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range []struct {
				name, text, detail string
				uuid, trailing     bool
			}{
				{"too_long", strings.Repeat("q", 17), helloDecode, true, false},
				{"empty", "", "", true, false},
				{"unicode", "Tést", invalidName, true, false},
				{"space", "With Space", invalidName, true, false},
				{"punctuation", "Test&Name", "", true, false},
				{"missing_uuid", "LoginProbe", helloDecode, false, false},
				{"trailing_hello", "LoginProbe", trailingHello, true, true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					c, r, w := client(t, target.addr)
					defer c.Close()
					if err := handshake(w, server.NextLogin); err != nil {
						t.Fatal(err)
					}
					var b protocol.Buffer
					b.String(tc.text)
					if tc.uuid {
						b.UUID([16]byte{})
					}
					if tc.trailing {
						b.Byte(0xa2)
					}
					if err := w.WritePacket(server.IDLoginStart, b.Bytes()); err != nil {
						t.Fatal(err)
					}
					expect(t, r, tc.detail)
				})
			}
			for _, tc := range []struct{ name, detail string }{
				{"wrong_challenge", invalidKey}, {"short_secret", invalidKey}, {"missing_challenge", keyDecode}, {"trailing_key", trailingKey},
			} {
				t.Run(tc.name, func(t *testing.T) {
					c, pr, pw := loginStart(t, target.addr, "LoginProbe")
					defer c.Close()
					hello := expect(t, pr, "")
					body := protocol.NewPacketReader(hello.Data)
					_, _ = body.String()
					der, derErr := body.ByteArray()
					challenge, challengeErr := body.ByteArray()
					if derErr != nil || challengeErr != nil || len(challenge) != 4 {
						t.Fatalf("invalid Encryption Request: %x", hello.Data)
					}
					key, err := x509.ParsePKIXPublicKey(der)
					if err != nil {
						t.Fatal(err)
					}
					public, ok := key.(*rsa.PublicKey)
					if !ok {
						t.Fatalf("Encryption Request key type %T", key)
					}
					secret := make([]byte, 16)
					if tc.name == "wrong_challenge" {
						challenge[0] ^= 0x20
					}
					if tc.name == "short_secret" {
						secret = secret[:15]
					}
					var b protocol.Buffer
					for _, raw := range [][]byte{secret, challenge} {
						enc, err := rsa.EncryptPKCS1v15(rand.Reader, public, raw)
						if err != nil {
							t.Fatal(err)
						}
						b.VarInt(int32(len(enc)))
						b.Raw(enc)
						if tc.name == "missing_challenge" {
							break
						}
					}
					if tc.name == "trailing_key" {
						b.Byte(0xa2)
					}
					if err := pw.WritePacket(server.IDLoginKey, b.Bytes()); err != nil {
						t.Fatal(err)
					}
					expect(t, pr, tc.detail)
				})
			}
		})
	}
}
