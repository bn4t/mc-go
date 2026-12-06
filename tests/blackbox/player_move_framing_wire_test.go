package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestMovePlayerFramingParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	const decodeError = "Internal Exception: io.netty.handler.codec.DecoderException: "
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, shape := range []struct {
				id                 int32
				name, class        string
				position, rotation bool
			}{
				{server.IDPlayMovePosSB, "move_player_pos", "Pos", true, false},
				{server.IDPlayMovePosRotSB, "move_player_pos_rot", "PosRot", true, true},
				{server.IDPlayMoveRotSB, "move_player_rot", "Rot", false, true},
				{server.IDPlayMoveStatusSB, "move_player_status_only", "StatusOnly", false, false},
			} {
				t.Run(shape.name, func(t *testing.T) {
					packet := "serverbound/minecraft:" + shape.name
					for _, tc := range []struct {
						name, reason string
						extra        int
					}{
						{"truncated", decodeError + "Failed to decode packet '" + packet + "'", -1},
						{"valid_flags", "", 0},
						{"trailing", fmt.Sprintf("%sjava.io.IOException: Packet play/%s (%s) was larger than I expected, found 1 bytes extra whilst reading packet %s", decodeError, packet, shape.class, packet), 1},
					} {
						t.Run(tc.name, func(t *testing.T) {
							peer := openChatTestPeer(t, target.addr, "MoveFraming")
							var body protocol.Buffer
							if shape.position {
								var position []byte
								for _, p := range peer.InitialPackets() {
									if p.ID != server.IDPlaySyncPos {
										continue
									}
									r := protocol.NewPacketReader(p.Data)
									if _, err := r.VarInt(); err != nil {
										t.Fatal(err)
									}
									var err error
									position, err = r.Read(24)
									if err != nil {
										t.Fatal(err)
									}
									break
								}
								if position == nil {
									t.Fatal("initial position packet missing")
								}
								body.Raw(position)
							}
							if shape.rotation {
								body.Float(0)
								body.Float(0)
							}
							body.Byte(0xff)
							data := body.Bytes()
							switch tc.extra {
							case -1:
								data = data[:len(data)-1]
							case 1:
								data = append(data, 0)
							}
							sendChatWirePacket(t, peer, shape.id, data)
							if tc.reason == "" {
								if err := peer.Command("list"); err != nil {
									t.Fatal(err)
								}
							}
							ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
							defer cancel()
							p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
								return p.ID == server.IDPlayDisconnect ||
									(p.ID == server.IDPlaySystemChatCB && bytes.Contains(p.Data, []byte("commands.list.players")))
							})
							if err != nil {
								t.Fatal(err)
							}
							if tc.reason == "" {
								if p.ID != server.IDPlaySystemChatCB {
									t.Fatalf("valid flags yielded packet %#x, body %x", p.ID, p.Data)
								}
								return
							}
							assertPlayDecodeDetail(t, ctx, peer, p, tc.reason)
						})
					}
				})
			}
		})
	}
}

func assertPlayDecodeDetail(t *testing.T, ctx context.Context, peer *conformance.PlayClient, p conformance.Packet, want string) {
	t.Helper()
	assertChatDisconnect(t, ctx, peer, p, "disconnect.genericReason")
	root, _ := nbt.ReadUnnamed(bytes.NewReader(p.Data))
	comp, _ := root.(map[string]any)
	args, _ := comp["with"].(nbt.List)
	if len(args.Items) != 1 || args.Items[0] != want {
		t.Fatalf("disconnect detail = %#v, want %q", comp, want)
	}
}
