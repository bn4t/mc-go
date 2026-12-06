package blackbox

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const secureProfileProbeName = "SecureWire"

var secureProfileProbeUUID = [16]byte{15: 45}

func secureProfileServices(t *testing.T, available bool) (*httptest.Server, *rsa.PrivateKey) {
	t.Helper()
	issuer, der := generateChatTestKey(t)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/publickeys":
			keys := []any{}
			if available {
				keys = append(keys, map[string]any{"publicKey": der})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"profilePropertyKeys": []any{}, "playerCertificateKeys": keys})
		case "/session/minecraft/hasJoined":
			if r.URL.Query().Get("username") != secureProfileProbeName || r.URL.Query().Get("serverId") == "" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "0000000000000000000000000000002d", "name": secureProfileProbeName, "properties": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fixture.Close)
	t.Setenv("JAVA_TOOL_OPTIONS", "-Dminecraft.api.session.host="+fixture.URL+" -Dminecraft.api.services.host="+fixture.URL+" -Dminecraft.api.profiles.host="+fixture.URL)
	return fixture, issuer
}

func openProfileLogin(t *testing.T, addr, username string, online bool) (net.Conn, *protocol.Reader, *protocol.Writer, protocol.Packet) {
	t.Helper()
	conn, reader, writer := loginStart(t, addr, username)
	t.Cleanup(func() { _ = conn.Close() })
	mustWrite := func(id int32, body []byte) {
		t.Helper()
		if err := writer.WritePacket(id, body); err != nil {
			t.Fatal(err)
		}
	}
	mustRead := func() protocol.Packet {
		t.Helper()
		p, err := reader.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if online {
		hello := mustRead()
		if hello.ID != server.IDLoginEncryptionReq {
			t.Fatalf("want Encryption Request, got %#x %x", hello.ID, hello.Data)
		}
		r := protocol.NewPacketReader(hello.Data)
		serverID, _ := r.String()
		der, derErr := r.ByteArray()
		challenge, challengeErr := r.ByteArray()
		authenticate, authErr := r.Bool()
		key, keyErr := x509.ParsePKIXPublicKey(der)
		pub, ok := key.(*rsa.PublicKey)
		if serverID != "" || derErr != nil || challengeErr != nil || len(challenge) != 4 || authErr != nil || !authenticate || keyErr != nil || !ok || r.Remaining() != 0 {
			t.Fatalf("invalid Encryption Request: %x", hello.Data)
		}
		var secret [16]byte
		if _, err := rand.Read(secret[:]); err != nil {
			t.Fatal(err)
		}
		var response protocol.Buffer
		for _, plaintext := range [][]byte{secret[:], challenge} {
			ciphertext, err := rsa.EncryptPKCS1v15(rand.Reader, pub, plaintext)
			if err != nil {
				t.Fatal(err)
			}
			response.VarInt(int32(len(ciphertext)))
			response.Raw(ciphertext)
		}
		mustWrite(server.IDLoginKey, response.Bytes())
		cr, cw, err := protocol.CipherStreams(conn, conn, secret[:])
		if err != nil {
			t.Fatal(err)
		}
		reader, writer = protocol.NewReader(cr), protocol.NewWriter(cw)
	}
	p := mustRead()
	if p.ID == server.IDLoginSetCompression {
		level, err := protocol.NewPacketReader(p.Data).VarInt()
		if err != nil {
			t.Fatal(err)
		}
		reader.SetThreshold(level)
		writer.SetThreshold(level)
		p = mustRead()
	}
	return conn, reader, writer, p
}

func openSecureProfilePlay(t *testing.T, addr string, online bool) (net.Conn, *protocol.Reader, *protocol.Writer, protocol.Packet) {
	t.Helper()
	conn, reader, writer, p := openProfileLogin(t, addr, secureProfileProbeName, online)
	mustWrite := func(id int32, body []byte) {
		t.Helper()
		if err := writer.WritePacket(id, body); err != nil {
			t.Fatal(err)
		}
	}
	mustRead := func() protocol.Packet {
		t.Helper()
		packet, err := reader.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		return packet
	}

	if p.ID != server.IDLoginSuccess {
		t.Fatalf("want Login Success, got %#x %x", p.ID, p.Data)
	}
	if online && !bytes.HasPrefix(p.Data, secureProfileProbeUUID[:]) {
		t.Fatalf("login did not use authenticated UUID: %x", p.Data)
	}
	mustWrite(server.IDLoginAcknowledged, nil)
	var info protocol.Buffer
	info.String("en_US")
	info.Byte(2)
	info.VarInt(0)
	info.Bool(true)
	info.Byte(0x7f)
	info.VarInt(1)
	info.Bool(false)
	info.Bool(true)
	info.VarInt(0)
	mustWrite(server.IDConfigClientInformation, info.Bytes())
	for {
		p = mustRead()
		switch p.ID {
		case server.IDConfigKnownPacksCB:
			mustWrite(server.IDConfigKnownPacks, []byte{0})
		case server.IDConfigKeepAliveCB:
			mustWrite(server.IDConfigKeepAliveSB, p.Data)
		case 0x05:
			mustWrite(server.IDConfigPongSB, p.Data)
		case server.IDConfigDisconnect:
			t.Fatalf("Configuration disconnected: %x", p.Data)
		case server.IDConfigFinish:
			mustWrite(server.IDConfigFinishAck, nil)
			p = mustRead()
			if p.ID != server.IDPlayJoinGame {
				t.Fatalf("want Play Login, got %#x %x", p.ID, p.Data)
			}
			awaitPlayReadyBlackbox(t, "secure profile", conn, reader, writer)
			return conn, reader, writer, p
		}
	}
}

func TestSecureProfileWireParity(t *testing.T) {
	for _, c := range []struct {
		name                  string
		online, enforce, keys bool
	}{
		{"enforced", true, true, true},
		{"disabled", true, false, true},
		{"offline", false, true, true},
		{"no_keys", true, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			service, issuer := secureProfileServices(t, c.keys)
			targets := requireBlackboxCfg(t, map[string]string{
				"online-mode":            strconv.FormatBool(c.online),
				"enforce-secure-profile": strconv.FormatBool(c.enforce),
			}, func(s *server.Server) {
				s.OnlineMode, s.EnforceSecureProfile = c.online, c.enforce
				s.HasJoinedURL = service.URL + "/session/minecraft/hasJoined"
				s.ProfileKeySetURL = service.URL + "/publickeys"
			})
			defer targets.cleanup()
			for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
				t.Run(target.name, func(t *testing.T) {
					enforce := c.online && c.enforce && c.keys
					var status struct {
						SecureChat json.RawMessage `json:"enforcesSecureChat"`
					}
					if err := json.Unmarshal([]byte(fetchStatusPayload(t, target.addr)), &status); err != nil {
						t.Fatal(err)
					}
					wantStatus := ""
					if enforce {
						wantStatus = "true"
					}
					if string(status.SecureChat) != wantStatus {
						t.Fatalf("status enforcesSecureChat = %q, want %q", status.SecureChat, wantStatus)
					}
					conn, pr, pw, join := openSecureProfilePlay(t, target.addr, c.online)
					if len(join.Data) < 2 || (join.Data[len(join.Data)-2] == 1) != c.online ||
						(join.Data[len(join.Data)-1] == 1) != enforce || join.Data[len(join.Data)-1] > 1 || join.Data[len(join.Data)-2] > 1 {
						t.Fatalf("Play Login flags do not match online=%t secure=%t: %x", c.online, enforce, join.Data)
					}
					await := func(label string, matches func(protocol.Packet) bool) protocol.Packet {
						t.Helper()
						if err := conn.SetReadDeadline(time.Now().Add(7 * time.Second)); err != nil {
							t.Fatal(err)
						}
						for {
							p, err := pr.ReadPacket()
							if err != nil {
								t.Fatalf("%s: %v", label, err)
							}
							switch p.ID {
							case server.IDPlayDisconnect:
								t.Fatalf("%s: unexpected disconnect %x", label, p.Data)
							case server.IDPlayKeepAliveCB:
								if err := pw.WritePacket(server.IDPlayKeepAliveSB, p.Data); err != nil {
									t.Fatal(err)
								}
							case server.IDPlayChunkBatchDone:
								if err := ackChunkBatch(pw); err != nil {
									t.Fatal(err)
								}
							}
							if matches(p) {
								return p
							}
						}
					}
					checkChat := func(marker string, deliveryID int32, reject string) {
						t.Helper()
						if enforce {
							deliveryID = server.IDPlaySystemChatCB
							marker = reject
						}
						p := await(marker, func(p protocol.Packet) bool {
							switch p.ID {
							case server.IDPlaySystemChatCB:
								return bytes.Contains(p.Data, []byte("chat.disabled."))
							case server.IDPlayPlayerChatCB, 0x21:
								return true
							default:
								return false
							}
						})
						if p.ID != deliveryID || !bytes.Contains(p.Data, []byte(marker)) {
							t.Fatalf("%s: got packet %#x %x, want %#x", marker, p.ID, p.Data, deliveryID)
						}
						if enforce {
							comp, err := nbt.ReadUnnamed(bytes.NewReader(p.Data))
							body, _ := comp.(map[string]any)
							if err != nil || body["translate"] != reject || body["color"] != "red" {
								t.Fatalf("unexpected secure chat feedback %#v (%v)", comp, err)
							}
						}
					}
					sendOrdinary := func(text string, when time.Time, signature []byte) {
						t.Helper()
						var chat protocol.Buffer
						chat.String(text)
						chat.Long(when.UnixMilli())
						chat.Long(testChatSalt)
						chat.Bool(signature != nil)
						chat.Raw(signature)
						chat.VarInt(0)
						chat.Raw([]byte{0, 0, 0, 1})
						if err := pw.WritePacket(server.IDPlayChatMessageSB, chat.Bytes()); err != nil {
							t.Fatal(err)
						}
					}
					when := time.Now()
					sendOrdinary("first unsigned chat", when, nil)
					checkChat("first unsigned chat", server.IDPlayPlayerChatCB, "chat.disabled.missingProfileKey")
					sendCommand(t, pw, "me plain emote")
					checkChat("plain emote", 0x21, "chat.disabled.invalid_command_signature")
					for _, marker := range []string{"empty signed envelope", "untrusted signature"} {
						var command protocol.Buffer
						command.String("me " + marker)
						command.Long(when.UnixMilli())
						command.Long(testChatSalt)
						if marker == "untrusted signature" {
							command.VarInt(1)
							command.String("action")
							command.Raw(make([]byte, 256))
						} else {
							command.VarInt(0)
						}
						command.VarInt(0)
						command.Raw([]byte{0, 0, 0, 1})
						if err := pw.WritePacket(server.IDPlayChatCommandSignedSB, command.Bytes()); err != nil {
							t.Fatal(err)
						}
						checkChat(marker, server.IDPlayPlayerChatCB, "chat.disabled.missingProfileKey")
					}
					sendCommand(t, pw, "list")
					await("list command", func(p protocol.Packet) bool {
						return p.ID == server.IDPlaySystemChatCB && bytes.Contains(p.Data, []byte("commands.list.players"))
					})
					if !enforce {
						return
					}

					key, der := generateChatTestKey(t)
					session := [16]byte{37}
					certificate := certifyChatTestKey(t, issuer, der, session, secureProfileProbeUUID, time.Now().Add(time.Hour).UnixMilli())
					if err := pw.WritePacket(server.IDPlayChatSessionUpdateSB, certificate); err != nil {
						t.Fatal(err)
					}
					await("trusted chat session", func(p protocol.Packet) bool {
						return p.ID == server.IDPlayPlayerInfoUpdate && bytes.Contains(p.Data, certificate)
					})
					sender := signedChatTestSender{key: key, uuid: secureProfileProbeUUID, session: session}
					const text = "verified chat after missing profile key"
					signature, _ := sender.sign(t, 0, when, text, nil)
					sendOrdinary(text, when, signature)
					await("verified chat", func(p protocol.Packet) bool {
						return p.ID == server.IDPlayPlayerChatCB && bytes.Contains(p.Data, signature) && bytes.Contains(p.Data, []byte(text))
					})
				})
			}
		})
	}
}
