//go:build blackbox

package blackbox

import (
	"bytes"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPlayerLoadedBodyParity(t *testing.T) {
	const emptyName, trailingName = "LoadedBodyOK", "LoadedBodyTail"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(emptyName, trailingName)},
		func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(emptyName, 4)
			s.SetOpLevel(trailingName, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{
		{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			for _, test := range []struct {
				name, player string
				body         []byte
			}{
				{"empty", emptyName, nil},
				{"one_trailing_byte", trailingName, []byte{0x7f}},
			} {
				t.Run(test.name, func(t *testing.T) {
					// This join completes Configuration without reporting Player Loaded.
					conn, pr, pw := joinPlayQuietView(t, endpoint.addr, test.player, 2)
					defer conn.Close()
					if err := conn.SetDeadline(time.Now().Add(60 * time.Second)); err != nil {
						t.Fatal(err)
					}
					peer := playSession{conn: conn, pr: pr, pw: pw}
					var entity int32
					appearanceReadUntil(t, peer, func(packet protocol.Packet) bool {
						r := protocol.NewPacketReader(packet.Data)
						if packet.ID == server.IDPlayJoinGame {
							var err error
							entity, err = r.Int()
							if err != nil || entity <= 0 {
								t.Fatalf("Join Game entity %d: %v", entity, err)
							}
						}
						if packet.ID != server.IDPlayUpdateAttributes {
							return false
						}
						id, err := r.VarInt()
						return err == nil && entity != 0 && id == entity
					})
					appearanceFence(t, peer, "loaded-body-admitted-"+test.name, nil)
					checkPlayerLoadedBody(t, peer, test.body)
				})
			}
		})
	}
}

const trailingPlayerLoadedReason = "Internal Exception: io.netty.handler.codec.DecoderException: java.io.IOException: Packet " +
	"play/serverbound/minecraft:player_loaded (ServerboundPlayerLoadedPacket) " +
	"was larger than I expected, found 1 bytes extra whilst reading packet serverbound/minecraft:player_loaded"

func checkPlayerLoadedBody(t *testing.T, peer playSession, body []byte) {
	t.Helper()
	if err := peer.conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	appearanceWrite(t, peer, server.IDPlayPlayerLoadedSB, body)
	const marker = "loaded-body-later-owner"
	var request protocol.Buffer
	request.String("tellraw @s \"" + marker + "\"")
	writeErr := peer.pw.WritePacket(server.IDPlayChatCommandSB, request.Bytes())
	trailing := len(body) != 0
	if !trailing && writeErr != nil {
		t.Fatalf("owner command after empty Player Loaded: %v", writeErr)
	}

	var receipt, disconnect bool
	for {
		packet, err := peer.pr.ReadPacket()
		if err != nil {
			if !trailing || !disconnect || !loginBodyPeerClosed(err) {
				t.Fatalf("Player Loaded body %x: owner receipt=%t, Play Disconnect=%t, read=%v, following write=%v",
					body, receipt, disconnect, err, writeErr)
			}
			if receipt {
				t.Error("owner command replied after the malformed Player Loaded")
			}
			t.Logf("trailing byte produced typed Play Disconnect followed by peer closure (%v)", err)
			return
		}
		if packet.ID == server.IDPlayDisconnect {
			reader := bytes.NewReader(packet.Data)
			reason, decodeErr := nbt.ReadUnnamed(reader)
			if !trailing {
				t.Fatalf("empty Player Loaded produced Play Disconnect: %#v, error %v", reason, decodeErr)
			}
			want := map[string]any{
				"translate": "disconnect.genericReason",
				"with":      nbt.List{Elem: nbt.TagString, Items: []any{trailingPlayerLoadedReason}},
			}
			if disconnect || decodeErr != nil || reader.Len() != 0 || !reflect.DeepEqual(reason, want) {
				t.Errorf("Player Loaded Play Disconnect after prior=%t: reason=%#v, error=%v, trailing=%d, want %#v",
					disconnect, reason, decodeErr, reader.Len(), want)
			}
			disconnect = true
			continue
		}
		if compactSaveLiteralToken(conformance.Packet{ID: packet.ID, Data: packet.Data}, marker) {
			receipt = true
			if !trailing {
				t.Log("empty Player Loaded received its following owner receipt")
				return
			}
		}
		if !disconnect {
			answerLiveness(t, peer, packet)
		}
	}
}
