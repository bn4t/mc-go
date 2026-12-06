package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPlayerChatVisibilityParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("VisibleSender", "VisibleListener"),
	}, nil)
	defer targets.cleanup()

	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			open := func(name string) *conformance.PlayClient {
				peer, err := conformance.OpenPlay(t.Context(), conformance.Config{
					Endpoint: target.address, Protocol: server.ProtocolVersion,
					Username: name, Timeout: 15 * time.Second,
				})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = peer.Close() })
				return peer
			}
			sender := open("VisibleSender")
			listener := open("VisibleListener")
			rate := 24
			fence := func(t *testing.T, ctx context.Context, peer *conformance.PlayClient, text string) *conformance.Packet {
				rate++
				return chatVisibilityFence(t, ctx, peer, rate, text)
			}
			setMode := func(t *testing.T, ctx context.Context, peer *conformance.PlayClient, mode int32) {
				var b protocol.Buffer
				b.String("en_us")
				b.Byte(2)
				b.VarInt(mode)
				b.Bool(true)
				b.Byte(0x7f)
				b.VarInt(1)
				b.Bool(false)
				b.Bool(true)
				b.VarInt(0)
				sendChatWirePacket(t, peer, server.IDPlayClientInfoSB, b.Bytes())
				fence(t, ctx, peer, "")
				for range 2 {
					if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayUpdateTime }); err != nil {
						t.Fatalf("waiting for time update after Client Information: %v", err)
					}
				}
			}
			var listenerIndex int32
			for i, tc := range []struct {
				name string
				mode int32
				want bool
			}{
				{"full", 0, true},
				{"system", 1, false},
				{"hidden", 2, false},
				{"full_again", 0, true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
					defer cancel()
					setMode(t, ctx, listener, tc.mode)
					text := "visibility receive " + strconv.Itoa(i)
					sendChatWirePacket(t, sender, server.IDPlayChatMessageSB, unsignedChatBody(text))
					own := waitForChatAckProbe(t, ctx, sender, text, "")
					fence(t, ctx, sender, "")
					p := fence(t, ctx, listener, text)
					if (p != nil) != tc.want {
						t.Fatalf("listener mode %d received Player Chat: %t, want %t", tc.mode, p != nil, tc.want)
					}
					if p != nil {
						assertUnsignedChatIndex(t, *p, listenerIndex)
						listenerIndex++
					}
					assertUnsignedChatIndex(t, own, int32(i))
				})
			}
			t.Run("hidden_sender", func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				setMode(t, ctx, sender, 2)
				const text = "visibility hidden sender"
				sendChatWirePacket(t, sender, server.IDPlayChatMessageSB, unsignedChatBody(text))
				p, err := sender.WaitPacket(ctx, func(p conformance.Packet) bool {
					return (p.ID == server.IDPlaySystemChatCB && bytes.Contains(p.Data, []byte("chat.disabled.options"))) ||
						p.ID == server.IDPlayPlayerChatCB ||
						p.ID == server.IDPlayDisconnect
				})
				if err != nil || p.ID != server.IDPlaySystemChatCB {
					t.Fatalf("hidden sender expected System Chat, got %#x, %v", p.ID, err)
				}
				payload := bytes.NewReader(p.Data)
				value, err := nbt.ReadUnnamed(payload)
				component, _ := value.(map[string]any)
				overlay, overlayErr := protocol.ReadBool(payload)
				if err != nil || overlayErr != nil || overlay || payload.Len() != 0 ||
					component["translate"] != "chat.disabled.options" || component["color"] != "red" {
					t.Fatalf("hidden sender response = %#v, overlay %t, errors %v %v", value, overlay, err, overlayErr)
				}
				fence(t, ctx, sender, "")
				if fence(t, ctx, listener, text) != nil {
					t.Fatal("listener received chat from hidden sender")
				}
			})
			t.Run("system_only_sender", func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				setMode(t, ctx, sender, 1)
				const text = "visibility system sender"
				sendChatWirePacket(t, sender, server.IDPlayChatMessageSB, unsignedChatBody(text))
				p := waitForChatAckProbe(t, ctx, listener, text, "")
				assertUnsignedChatIndex(t, p, listenerIndex)
				if fence(t, ctx, sender, text) != nil {
					t.Fatal("system-only sender received its own Player Chat")
				}
			})
		})
	}
}

// A changed tick rate is applied on the game thread after the prior packet.
// It reaches clients in every chat mode.
func chatVisibilityFence(t *testing.T, ctx context.Context, peer *conformance.PlayClient, rate int, text string) *conformance.Packet {
	t.Helper()
	if err := peer.Command("tick rate " + strconv.Itoa(rate)); err != nil {
		t.Fatal(err)
	}
	var found *conformance.Packet
	rateBits := math.Float32bits(float32(rate))
	_, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		if text != "" && p.ID == server.IDPlayPlayerChatCB && bytes.Contains(p.Data, []byte(text)) {
			found = &p
		}
		return p.ID == server.IDPlayTickingState && len(p.Data) == 5 && binary.BigEndian.Uint32(p.Data[:4]) == rateBits
	})
	if err != nil {
		t.Fatalf("waiting for tick rate %d: %v", rate, err)
	}
	return found
}
