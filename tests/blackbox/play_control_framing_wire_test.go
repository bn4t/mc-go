package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPlayControlFramingParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, shape := range []struct {
				id          int32
				name, class string
				enumSize    int32
			}{
				{server.IDPlayTeleportConfirmSB, "accept_teleportation", "ServerboundAcceptTeleportationPacket", 0},
				{server.IDPlayClientStatusSB, "client_command", "ServerboundClientCommandPacket", 3},
				{server.IDPlaySwingArmSB, "swing", "ServerboundSwingPacket", 2},
			} {
				t.Run(shape.name, func(t *testing.T) {
					packet := "serverbound/minecraft:" + shape.name
					failed := decoder + "Failed to decode packet '" + packet + "'"
					trailing := fmt.Sprintf("%sjava.io.IOException: Packet play/%s (%s) was larger than I expected, found 1 bytes extra whilst reading packet %s", decoder, packet, shape.class, packet)
					type wireCase struct {
						name   string
						body   []byte
						detail string
					}
					cases := []wireCase{
						{"empty", nil, failed},
						{"incomplete_varint", []byte{0x80}, failed},
						{"trailing", []byte{0, 0}, trailing},
					}
					if shape.enumSize == 0 {
						cases = append(cases, wireCase{"unrelated_id", []byte{0xac, 0x02}, ""})
					} else {
						cases = append(cases, wireCase{"unknown_ordinal", []byte{byte(shape.enumSize)}, failed})
						for value := range shape.enumSize {
							cases = append(cases, wireCase{fmt.Sprintf("ordinal_%d", value), []byte{byte(value)}, ""})
						}
					}
					var negative protocol.Buffer
					negative.VarInt(-1)
					negativeDetail := ""
					if shape.enumSize > 0 {
						negativeDetail = failed
					}
					cases = append(cases, wireCase{"negative", negative.Bytes(), negativeDetail})
					for _, tc := range cases {
						t.Run(tc.name, func(t *testing.T) {
							peer := openChatTestPeer(t, target.addr, "ControlFraming")
							sendChatWirePacket(t, peer, shape.id, tc.body)
							assertPlayControlOutcome(t, peer, tc.detail)
						})
					}
				})
			}
		})
	}
}

func TestSwingAnimationWireParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			watcher := openChatTestPeer(t, target.addr, "SwingObserver")
			for hand, animation := range []byte{0, 3} {
				t.Run(fmt.Sprintf("hand_%d", hand), func(t *testing.T) {
					// A fresh player isolates each hand from the preceding swing.
					sender := openChatTestPeer(t, target.addr, fmt.Sprintf("SwingSender%d", hand))
					ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
					defer cancel()
					if _, err := watcher.WaitPacket(ctx, func(p conformance.Packet) bool {
						if p.ID != server.IDPlaySpawnEntity {
							return false
						}
						id, err := protocol.NewPacketReader(p.Data).VarInt()
						return err == nil && id == sender.EntityID
					}); err != nil {
						t.Fatalf("watcher did not receive sender spawn: %v", err)
					}
					sendChatWirePacket(t, sender, server.IDPlaySwingArmSB, []byte{byte(hand)})
					packet, err := watcher.WaitPacket(ctx, func(p conformance.Packet) bool {
						return p.ID == server.IDPlayEntityAnimation
					})
					if err != nil {
						t.Fatalf("waiting for animation: %v", err)
					}
					var want protocol.Buffer
					want.VarInt(sender.EntityID)
					want.Byte(animation)
					if !bytes.Equal(packet.Data, want.Bytes()) {
						t.Fatalf("animation = %x, want %x", packet.Data, want.Bytes())
					}
				})
			}
		})
	}
}

func assertPlayControlOutcome(t *testing.T, peer *conformance.PlayClient, detail string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	defer cancel()
	if detail != "" {
		p, err := peer.WaitDisconnect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		assertPlayDecodeDetail(t, ctx, peer, p, detail)
		return
	}
	if err := peer.Command("list"); err != nil {
		t.Fatal(err)
	}
	p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		return p.ID == server.IDPlayDisconnect || p.ID == server.IDPlaySystemChatCB && bytes.Contains(p.Data, []byte("commands.list.players"))
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != server.IDPlaySystemChatCB {
		t.Fatalf("valid packet yielded packet %#x, body %x", p.ID, p.Data)
	}
}
