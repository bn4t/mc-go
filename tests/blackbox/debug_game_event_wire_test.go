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

func TestDebugGameEventWireParity(t *testing.T) {
	const op = "DebugEventOp"
	const gameEvents = 15
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(op)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(op, 4)
	})
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	packetID := ids.PlayDebugEvent
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			operator := openChatTestPeer(t, target.addr, op)
			guest := openChatTestPeer(t, target.addr, "DebugEventGuest")
			capturePlayCommand(t, operator, "tp @s -1.5 -60 0.5", server.IDPlaySyncPos)
			capturePlayCommand(t, operator, "tp DebugEventGuest -1.5 -60 1.5")
			sendChatWirePacket(t, guest, server.IDPlayDebugSubscriptionRequestSB, []byte{1, gameEvents})
			capturePlayCommand(t, guest, "help")
			sendChatWirePacket(t, operator, server.IDPlayDebugSubscriptionRequestSB, []byte{2, 0, gameEvents})
			wait := func(id int32) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
				defer cancel()
				if _, err := operator.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id }); err != nil {
					t.Fatalf("waiting for packet %#x: %v", id, err)
				}
			}
			wait(ids.PlayDebugSample)
			check := func(packets []conformance.Packet, want []byte) {
				t.Helper()
				var events [][]byte
				for _, packet := range packets {
					if packet.ID == packetID {
						events = append(events, packet.Data)
					}
				}
				if want == nil && len(events) == 0 {
					return
				}
				if want == nil || len(events) != 1 || !bytes.Equal(events[0], want) {
					t.Fatalf("debug events %x, want %x", events, want)
				}
			}
			destroy := func() []conformance.Packet {
				capturePlayCommand(t, operator, "setblock -3 -60 2 minecraft:stone")
				return capturePlayCommand(t, operator, "setblock -3 -60 2 minecraft:air destroy", packetID)
			}
			check(destroy(), nil)
			capturePlayCommand(t, operator, "setblock -5 -60 2 minecraft:sculk_sensor")
			wait(ids.PlayUpdateTime)
			wait(ids.PlayUpdateTime)
			var expected protocol.Buffer
			expected.VarInt(gameEvents)
			expected.VarInt(5) // minecraft:block_destroy
			expected.Double(-2.5)
			expected.Double(-59.5)
			expected.Double(2.5)
			check(destroy(), expected.Bytes())
			// A second command from the guest supplies a stream receipt
			// after the triggering command has completed on the operator.
			check(capturePlayCommand(t, guest, "help", packetID), nil)
			sendChatWirePacket(t, operator, server.IDPlayDebugSubscriptionRequestSB, []byte{0})
			wait(ids.PlayUpdateTime)
			wait(ids.PlayUpdateTime)
			check(destroy(), nil)
		})
	}
}
