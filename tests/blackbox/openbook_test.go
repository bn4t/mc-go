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
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("DSP"),
	}, nil)
	defer targets.cleanup()

	run := func(addr string) (count int, sawShape bool, unsubNone bool) {
		c, pr, pw := joinPlayBlackbox(t, addr, "DSP")
		defer c.Close()
		// Window with no subscription must carry no debug_sample.
		var unsub int
		deadline := time.Now().Add(600 * time.Millisecond)
		for time.Now().Before(deadline) {
			_ = c.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
			for {
				p, err := pr.ReadPacket()
				if err != nil {
					break
				}
				if p.ID == 0x1e {
					unsub++
				}
			}
		}
		unsubNone = unsub == 0
		var sub protocol.Buffer
		sub.VarInt(1)
		sub.VarInt(0) // dedicated_server_tick_time
		if err := pw.WritePacket(server.IDPlayDebugSubscriptionRequestSB, sub.Bytes()); err != nil {
			t.Fatal(err)
		}
		deadline = time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			_ = c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
			for {
				p, err := pr.ReadPacket()
				if err != nil {
					break
				}
				if p.ID == 0x1e {
					count++
					r := protocol.NewPacketReader(p.Data)
					if n, err := r.VarInt(); err == nil && n >= 1 {
						ok := true
						for i := int32(0); i < n; i++ {
							if _, err := r.Long(); err != nil {
								ok = false
								break
							}
						}
						if ty, err := r.VarInt(); ok && err == nil && ty == 0 {
							sawShape = true
						}
					}
				}
			}
		}
		return
	}

	vCount, vShape, vUnsub := run(targets.vanilla)
	mCount, mShape, mUnsub := run(targets.mcgo)
	// 2s at ~20 Hz; allow generous slack for scheduling jitter.
	if vCount < 20 {
		t.Fatalf("vanilla emitted %d debug_sample in 2s, want ~40", vCount)
	}
	if mCount < 20 {
		t.Fatalf("mc-go emitted %d debug_sample in 2s, want ~40", mCount)
	}
	if !vShape {
		t.Fatal("vanilla debug_sample payload never parsed as {long[], varint 0}")
	}
	if !mShape {
		t.Fatal("mc-go debug_sample payload never parsed as {long[], varint 0}")
	}
	if !vUnsub {
		t.Fatal("vanilla emitted debug_sample before any subscription")
	}
	if !mUnsub {
		t.Fatal("mc-go emitted debug_sample before any subscription")
	}
}
