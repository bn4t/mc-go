package blackbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPlayerInfoProfileAndHatWireParity(t *testing.T) {
	const name = "PresenceWire"
	for _, online := range []bool{false, true} {
		mode := "offline"
		if online {
			mode = "online"
		}
		t.Run(mode, func(t *testing.T) {
			props := map[string]string{"gamemode": "survival"}
			uuid := server.OfflineUUID(name)
			var fixture *httptest.Server
			if online {
				props["online-mode"] = "true"
				uuid = [16]byte{15: 45}
				fixture = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case "/publickeys":
						_, _ = w.Write([]byte(`{"profilePropertyKeys":[],"playerCertificateKeys":[]}`))
					case "/session/minecraft/hasJoined":
						_ = json.NewEncoder(w).Encode(map[string]any{
							"id": "0000000000000000000000000000002d", "name": name,
							"properties": []map[string]string{
								{"name": "example_tag", "value": "value"},
								{"name": "example_sig", "value": "other", "signature": "AQID"},
							},
						})
					default:
						http.NotFound(w, r)
					}
				}))
				defer fixture.Close()
				t.Setenv("JAVA_TOOL_OPTIONS", os.Getenv("JAVA_TOOL_OPTIONS")+
					" -Dminecraft.api.session.host="+fixture.URL+" -Dminecraft.api.services.host="+fixture.URL+" -Dminecraft.api.profiles.host="+fixture.URL)
			}
			targets := requireBlackboxCfg(t, props, func(s *server.Server) {
				s.GameMode = server.GameModeSurvival
				s.OnlineMode = online
				if fixture != nil {
					s.HasJoinedURL = fixture.URL + "/session/minecraft/hasJoined"
					s.ProfileKeySetURL = fixture.URL + "/publickeys"
				}
			})
			defer targets.cleanup()
			var full protocol.Buffer
			full.Byte(0xff)
			full.VarInt(1)
			full.UUID(uuid)
			full.String(name)
			if online {
				full.Raw([]byte("\x02\x0bexample_tag\x05value\x00\x0bexample_sig\x05other\x01\x04AQID"))
			} else {
				full.VarInt(0)
			}
			full.Raw([]byte{0, 0, 1, 0, 0, 0, 1}) // chat, survival, listed, ping, name, priority, hat
			fullPrefix := full.Bytes()[:18]
			var hat protocol.Buffer
			hat.Byte(0x80)
			hat.VarInt(1)
			hat.UUID(uuid)
			hat.Bool(false)
			for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
				t.Run(target.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
					defer cancel()
					var observer *conformance.PlayClient
					if !online {
						observer = openChatTestPeer(t, target.addr, "PresenceWatcher")
					}
					conn, reader, writer, _ := openProfileLogin(t, target.addr, name, online)
					defer conn.Close()
					if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
						t.Fatal(err)
					}
					scanConfigForKnownPacks(t, target.addr, reader)
					if err := writer.WritePacket(server.IDConfigClientInformation, presenceClientInformation(64, 1)); err != nil {
						t.Fatal(err)
					}
					sendKnownPacks(t, writer, "26.2")
					receiveFinishConfiguration(t, reader)
					if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
						t.Fatal(err)
					}
					assertSelf := func(prefix, want []byte) {
						t.Helper()
						for {
							p := waitForWirePacket(t, reader, server.IDPlayPlayerInfoUpdate)
							if bytes.HasPrefix(p.Data, prefix) {
								if !bytes.Equal(p.Data, want) {
									t.Fatalf("self Player Info %x, want %x", p.Data, want)
								}
								return
							}
						}
					}
					assertObserver := func(prefix, want []byte) {
						t.Helper()
						if observer == nil {
							return
						}
						p, err := observer.WaitPacket(ctx, func(p conformance.Packet) bool {
							return p.ID == server.IDPlayPlayerInfoUpdate && bytes.HasPrefix(p.Data, prefix)
						})
						if err != nil || !bytes.Equal(p.Data, want) {
							t.Fatalf("observer Player Info %x, want %x: %v", p.Data, want, err)
						}
					}
					assertSelf(fullPrefix, full.Bytes())
					assertObserver(fullPrefix, full.Bytes())
					if err := writer.WritePacket(server.IDPlayClientInfoSB, presenceClientInformation(0, 1)); err != nil {
						t.Fatal(err)
					}
					assertSelf(hat.Bytes()[:18], hat.Bytes())
					assertObserver(hat.Bytes()[:18], hat.Bytes())
				})
			}
		})
	}
}

func TestClientAppearanceWireParity(t *testing.T) {
	const name = "AppearanceWire"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			watcher := openChatTestPeer(t, target.addr, "AppearanceWatch")
			peer := openChatTestPeer(t, target.addr, name)
			wait := func(client *conformance.PlayClient, match func(conformance.Packet) bool) conformance.Packet {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				p, err := client.WaitPacket(ctx, match)
				if err != nil {
					t.Fatalf("%s waiting for player appearance metadata: %v", client.Username(), err)
				}
				return p
			}
			wait(watcher, func(p conformance.Packet) bool {
				if p.ID != server.IDPlaySpawnEntity {
					return false
				}
				id, err := protocol.NewPacketReader(p.Data).VarInt()
				return err == nil && id == peer.EntityID
			})
			capturePlayCommand(t, peer, "tp @s 0.5 -60 0.5", server.IDPlaySyncPos)
			var entity protocol.Buffer
			entity.VarInt(peer.EntityID)
			bodyForPlayer := func(p conformance.Packet) []byte {
				if p.ID != server.IDPlayEntityMetadata || !bytes.HasPrefix(p.Data, entity.Bytes()) {
					return nil
				}
				return p.Data[len(entity.Bytes()):]
			}
			check := func(info []byte, wanted ...byte) {
				t.Helper()
				sendChatWirePacket(t, peer, server.IDPlayClientInfoSB, info)
				for _, client := range []*conformance.PlayClient{peer, watcher} {
					p := wait(client, func(p conformance.Packet) bool {
						body := bodyForPlayer(p)
						return len(body) > 0 && body[0] == wanted[0]
					})
					if !bytes.Equal(bodyForPlayer(p), wanted) {
						t.Fatalf("%s received appearance %x, want %x", client.Username(), bodyForPlayer(p), wanted)
					}
				}
			}
			left := []byte{15, 42, 0, 16, 0, 5, 0xff}
			check(presenceClientInformation(5, 0), left...)
			late := openChatTestPeer(t, target.addr, "AppearanceLate")
			matchesPairing := func(p conformance.Packet) bool {
				body := bodyForPlayer(p)
				if len(body) == 0 {
					return false
				}
				r := protocol.NewPacketReader(body)
				var hasHand, hasSkin bool
				for r.Remaining() > 0 {
					index, err := r.Byte()
					if err != nil || index == 0xff {
						return hasHand && hasSkin
					}
					kind, err := r.VarInt()
					if err != nil {
						t.Fatalf("invalid appearance pairing metadata %x", body)
					}
					if kind == 42 {
						hand, err := r.VarInt()
						hasHand = err == nil && index == 15 && hand == 0
						continue
					}
					value, ok := readMetaValue(r, int(kind))
					if !ok {
						t.Fatalf("unsupported player pairing metadata %x at index %d, type %d", body, index, kind)
					}
					if index == 16 && kind == 0 && value == 5 {
						hasSkin = true
					}
				}
				return false
			}
			var paired bool
			for _, p := range late.InitialPackets() {
				paired = paired || matchesPairing(p)
			}
			if !paired {
				// Leave the actor's tracking range before returning. A
				// teleport within the same window cannot create a new pairing.
				teleportLate := func(x float64) {
					t.Helper()
					command := fmt.Sprintf("tp AppearanceLate %.1f -60 0.5 0 0", x)
					replies := capturePlayCommand(t, peer, command)
					confirmed := false
					for _, reply := range replies {
						confirmed = confirmed || chatKey(reply.Data) == "commands.teleport.success.location.single"
					}
					if !confirmed {
						t.Fatalf("%q did not complete: %v", command, replies)
					}
					wait(late, func(p conformance.Packet) bool {
						if p.ID != server.IDPlaySyncPos {
							return false
						}
						r := protocol.NewPacketReader(p.Data)
						_, idErr := r.VarInt()
						position, posErr := r.Double()
						return idErr == nil && posErr == nil && position == x
					})
					if err := late.Move(x, -60, 0.5, 0, 0, true); err != nil {
						t.Fatal(err)
					}
				}
				teleportLate(256.5)
				wait(late, func(p conformance.Packet) bool {
					if p.ID != server.IDPlayChunkData {
						return false
					}
					r := protocol.NewPacketReader(p.Data)
					x, errX := r.Int()
					z, errZ := r.Int()
					return errX == nil && errZ == nil && x == 16 && z == 0
				})
				teleportLate(2.5)
				wait(late, matchesPairing)
			}
			check(presenceClientInformation(5, 1), 15, 42, 1, 0xff)
			check(presenceClientInformation(0, 1), 16, 0, 0, 0xff)
		})
	}
}

func presenceClientInformation(skin byte, hand int32) []byte {
	var b protocol.Buffer
	b.String("en_us")
	b.Byte(2)
	b.VarInt(0)
	b.Bool(true)
	b.Byte(skin)
	b.VarInt(hand)
	b.Bool(false)
	b.Bool(true)
	b.VarInt(0)
	return b.Bytes()
}
