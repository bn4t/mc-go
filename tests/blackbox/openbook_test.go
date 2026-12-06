package blackbox

// TestOpenBookParity checks the hand field in the open_book packet
// when the used item's written-book content opens the screen.

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestOpenBookParity(t *testing.T) {
	const name = "BkP"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			for i, tc := range []struct {
				item string
				hand int32
				open bool
			}{
				{`weapon.mainhand with minecraft:written_book[written_book_content={title:{raw:"T"},author:"dev",generation:0,pages:[{raw:"p1"}]}]`, 0, true},
				{`weapon.offhand with minecraft:writable_book[written_book_content={title:{raw:"T"},author:"dev"}]`, 1, true},
				{"weapon.mainhand with minecraft:written_book", 0, false},
			} {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				if err := peer.Command("item replace entity @s " + tc.item); err != nil {
					t.Fatal(err)
				}
				assigned, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == server.IDPlayDisconnect ||
						p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "commands.item.entity.set.success.single"
				})
				if err != nil || assigned.ID != server.IDPlaySystemChatCB {
					t.Fatalf("assigning %s yielded packet %#x, error %v", tc.item, assigned.ID, err)
				}

				seq := int32(i + 1)
				var use protocol.Buffer
				use.VarInt(tc.hand)
				use.VarInt(seq)
				use.Float(0)
				use.Float(0)
				sendChatWirePacket(t, peer, server.IDPlayUseItemSB, use.Bytes())
				opened := 0
				for {
					p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
						return p.ID == server.IDPlayOpenBook || p.ID == server.IDPlayBlockChangedAck || p.ID == server.IDPlayDisconnect ||
							p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "commands.list.players"
					})
					if err != nil || p.ID == server.IDPlayDisconnect {
						t.Fatalf("using %s yielded packet %#x, error %v", tc.item, p.ID, err)
					}
					if p.ID == server.IDPlayOpenBook {
						opened++
						if !tc.open || !bytes.Equal(p.Data, []byte{byte(tc.hand)}) {
							t.Fatalf("using %s produced unexpected open_book body %x", tc.item, p.Data)
						}
					}
					if p.ID == server.IDPlayBlockChangedAck {
						r := protocol.NewPacketReader(p.Data)
						if ack, err := r.VarInt(); err != nil || ack != seq || r.Remaining() != 0 {
							t.Fatalf("using %s: ack %x, want sequence %d", tc.item, p.Data, seq)
						}
						if err := peer.Command("list"); err != nil {
							t.Fatal(err)
						}
					}
					if p.ID == server.IDPlaySystemChatCB {
						break
					}
				}
				if tc.open && opened != 1 {
					t.Fatalf("using %s generated %d open_book packets, want 1", tc.item, opened)
				}
				cancel()
			}
		})
	}
}

// TestDebugSampleParity subscribes to dedicated_server_tick_time on
// both servers and requires the debug_sample stream to arrive on the
// wall tick (~20 Hz), with the vanilla shape {long[] sample, varint 0
// TICK_TIME}. Sample values are real tick nanos — inherently unequal —
// so only the shape and cadence are compared.
func TestDebugSampleParity(t *testing.T) {
	const name = "DSP"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			next := func() conformance.Packet {
				t.Helper()
				packet, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == ids.PlayDebugSample || p.ID == ids.PlayUpdateTime && len(p.Data) == 9 && p.Data[8] == 0
				})
				if err != nil {
					t.Fatal(err)
				}
				return packet
			}
			if p := next(); p.ID != ids.PlayUpdateTime {
				t.Fatalf("debug sample before subscription: %x", p.Data)
			}
			sendChatWirePacket(t, peer, server.IDPlayDebugSubscriptionRequestSB, []byte{1, 0})
			validateSample := func(p conformance.Packet) {
				t.Helper()
				r := protocol.NewPacketReader(p.Data)
				count, err := r.VarInt()
				if err != nil || count != 4 {
					t.Fatalf("sample header %x, want four durations", p.Data)
				}
				for range count {
					if duration, err := r.Long(); err != nil || duration < 0 {
						t.Fatalf("invalid sample duration %d, error %v", duration, err)
					}
				}
				kind, err := r.VarInt()
				if err != nil || kind != 0 || r.Remaining() != 0 {
					t.Fatalf("invalid tick timing sample kind or tail: %x", p.Data)
				}
			}
			for p := next(); ; p = next() {
				if p.ID == ids.PlayDebugSample {
					validateSample(p)
					break
				}
			}
			boundary := func() (age int64, samples int) {
				t.Helper()
				for {
					p := next()
					if p.ID == ids.PlayDebugSample {
						validateSample(p)
						samples++
						continue
					}
					age, _ := protocol.NewPacketReader(p.Data).Long()
					return age, samples
				}
			}
			begin, _ := boundary()
			for range 2 {
				end, samples := boundary()
				if ticks := end - begin; ticks <= 0 || int64(samples) != ticks {
					t.Fatalf("%d samples across %d elapsed server ticks, want one per tick", samples, ticks)
				}
				begin = end
			}
		})
	}
}
