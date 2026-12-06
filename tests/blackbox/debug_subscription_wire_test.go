package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestDebugSubscriptionWireParity(t *testing.T) {
	const op = "DebugWireOp"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(op)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(op, 4)
	})
	defer targets.cleanup()

	const packet = "serverbound/minecraft:debug_subscription_request"
	const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
	const failed = decoder + "Failed to decode packet '" + packet + "'"
	const trailing = decoder + "java.io.IOException: Packet play/" + packet + " (ServerboundDebugSubscriptionRequestPacket) was larger than I expected, found 1 bytes extra whilst reading packet " + packet
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range []struct {
				name   string
				body   []byte
				detail string
			}{
				{"empty_set", []byte{0}, ""},
				{"last_registry_entry", []byte{1, 15}, ""},
				{"32_entries", append([]byte{32}, bytes.Repeat([]byte{0}, 32)...), ""},
				{"missing_count", nil, failed},
				{"missing_entry", []byte{1}, failed},
				{"unknown_registry_entry", []byte{1, 16}, failed},
				{"33_entries", append([]byte{33}, bytes.Repeat([]byte{0}, 33)...), failed},
				{"trailing", []byte{0, 0}, trailing},
			} {
				t.Run(tc.name, func(t *testing.T) {
					user := openChatTestPeer(t, target.addr, "DebugWireGuest")
					sendChatWirePacket(t, user, server.IDPlayDebugSubscriptionRequestSB, tc.body)
					assertPlayControlOutcome(t, user, tc.detail)
				})
			}

			operator := openChatTestPeer(t, target.addr, op)
			guest := openChatTestPeer(t, target.addr, "DebugWireGuest")
			sendChatWirePacket(t, guest, server.IDPlayDebugSubscriptionRequestSB, []byte{1, 0})
			sendChatWirePacket(t, operator, server.IDPlayDebugSubscriptionRequestSB, []byte{2, 0, 0})
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			const debugSample = 0x1e
			p, err := operator.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == debugSample || p.ID == server.IDPlayDisconnect
			})
			if err != nil || p.ID != debugSample {
				t.Fatalf("operator subscription yielded packet %#x, error %v", p.ID, err)
			}
			r := protocol.NewPacketReader(p.Data)
			n, err := r.VarInt()
			if err != nil || n != 4 {
				t.Fatalf("tick timing sample count %d, body %x, error %v", n, p.Data, err)
			}
			for range n {
				if _, err := r.Long(); err != nil {
					t.Fatalf("truncated tick timing sample %x: %v", p.Data, err)
				}
			}
			kind, kindErr := r.VarInt()
			if kindErr != nil || kind != 0 || r.Remaining() != 0 {
				t.Fatalf("tick timing sample body %x, want four longs and kind zero", p.Data)
			}

			sendChatWirePacket(t, operator, server.IDPlayDebugSubscriptionRequestSB, []byte{0})
			for _, quiet := range []*conformance.PlayClient{guest, operator} {
				if err := quiet.Command("list"); err != nil {
					t.Fatal(err)
				}
				if _, err := quiet.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "commands.list.players"
				}); err != nil {
					t.Fatalf("%s request receipt: %v", quiet.Username(), err)
				}
				for range 2 {
					p, err := quiet.WaitPacket(ctx, func(p conformance.Packet) bool {
						return p.ID == debugSample || p.ID == server.IDPlayUpdateTime || p.ID == server.IDPlayDisconnect
					})
					if err != nil || p.ID != server.IDPlayUpdateTime {
						t.Fatalf("%s subscription silence yielded packet %#x, body %x, error %v", quiet.Username(), p.ID, p.Data, err)
					}
				}
			}
		})
	}
}
