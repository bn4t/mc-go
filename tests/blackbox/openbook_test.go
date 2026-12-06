package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestOpenBookParity verifies the hand in Open Book for both book item
// types carrying written content, the first resolved slot update, and no
// opening for a bare written book.
func TestOpenBookParity(t *testing.T) {
	const player = "BkP"
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor(player),
	}, nil)
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, address string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			client := compactSaveOpen(t, ctx, endpoint.address, 776, player)
			var held protocol.Buffer
			held.Short(0)
			if err := client.SendPacket(server.IDPlayHeldChangeSB, held.Bytes()); err != nil {
				t.Fatal(err)
			}

			for i, tc := range []struct {
				name, item, slot, title, pages, wirePages string
				hand                                      int32
			}{
				{"main written", "written_book", "weapon.mainhand", "Held written", `[{raw:"p1",filtered:"Filtered p1"}]`, "p1/Filtered p1", 0},
				{"offhand writable", "writable_book", "weapon.offhand", "Held writable", `[]`, "", 1},
				{"bare written", "written_book", "weapon.mainhand", "", "", "", 0},
			} {
				t.Run(tc.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
					defer cancel()
					sequence := int32(i + 1)
					checkResolution := tc.hand == 0 && tc.title != ""
					item := "minecraft:" + tc.item
					var beforeBook string
					if tc.title != "" {
						item += fmt.Sprintf(`[written_book_content={title:{raw:%q},author:"dev",pages:%s}]`, tc.title, tc.pages)
						beforeBook = fmt.Sprintf(`%q/""|dev|0|%s|false`, tc.title, tc.wirePages)
					}
					if err := client.Command("item replace entity @s " + tc.slot + " with " + item); err != nil {
						t.Fatal(err)
					}
					var installed, slotReady bool
					beforeState := int32(-1)
					setup := func(p conformance.Packet) bool {
						if p.ID == server.IDPlaySystemChatCB {
							key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
							installed = installed || ok && key == "commands.item.entity.set.success.single"
						}
						if stack, state, ok := openBookHeldSlot(t, p, tc.hand); ok && stack.ID == world.ItemIDs[tc.item] &&
							stack.Count == 1 && stack.BookWritten == beforeBook {
							if state >= 0 {
								beforeState = state
							}
							slotReady = !checkResolution || beforeState >= 0
						}
						return installed && slotReady
					}
					if err := compactSaveFence(ctx, client, fmt.Sprintf("book-installed-%d", sequence), func(p conformance.Packet) { setup(p) }); err != nil || !installed {
						t.Fatalf("install %s: success=%t error=%v", tc.slot, installed, err)
					}
					if !slotReady {
						if _, err := client.WaitPacket(ctx, setup); err != nil {
							t.Fatalf("held %s inventory receipt: %v", tc.slot, err)
						}
					}

					var use protocol.Buffer
					use.VarInt(tc.hand)
					use.VarInt(sequence)
					use.Float(0)
					use.Float(0)
					if err := client.SendPacket(server.IDPlayUseItemSB, use.Bytes()); err != nil {
						t.Fatal(err)
					}
					var acks, opens, resolvedSlots int
					observe := func(p conformance.Packet) {
						switch p.ID {
						case server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory:
							if !checkResolution {
								return
							}
							stack, state, ok := openBookHeldSlot(t, p, tc.hand)
							if !ok {
								return
							}
							wantBook := strings.TrimSuffix(beforeBook, "|false") + "|true"
							if opens != 0 || state < 0 || (state-beforeState)&32767 != 1 ||
								stack.ID != world.ItemIDs[tc.item] || stack.Count != 1 || stack.BookWritten != wantBook {
								t.Fatalf("first-use slot state=%d from %d after %d Open Book, item=%d count=%d book=%s, want same resolved book %s",
									state, beforeState, opens, stack.ID, stack.Count, stack.BookWritten, wantBook)
							}
							resolvedSlots++
						case server.IDPlayBlockChangedAck:
							r := protocol.NewPacketReader(p.Data)
							ack, err := r.VarInt()
							if err != nil || ack != sequence || r.Remaining() != 0 {
								t.Fatalf("invalid use ACK %x: sequence=%d want=%d error=%v", p.Data, ack, sequence, err)
							}
							acks++
						case server.IDPlayOpenBook:
							if !bytes.Equal(p.Data, []byte{byte(tc.hand)}) {
								t.Fatalf("Open Book payload %x, want hand %d", p.Data, tc.hand)
							}
							opens++
						}
					}
					if _, err := client.WaitPacket(ctx, func(p conformance.Packet) bool {
						observe(p)
						return acks == 1
					}); err != nil {
						t.Fatalf("use ACK %d: %v", sequence, err)
					}
					if err := compactSaveFence(ctx, client, fmt.Sprintf("book-used-%d", sequence), observe); err != nil {
						t.Fatalf("after use ACK %d: %v", sequence, err)
					}
					wantOpens := 1
					if tc.title == "" {
						wantOpens = 0
					}
					if acks != 1 || opens != wantOpens {
						t.Fatalf("use sequence=%d hand=%d received %d ACK and %d Open Book, want 1 and %d",
							sequence, tc.hand, acks, opens, wantOpens)
					}
					if checkResolution && resolvedSlots != 1 {
						t.Fatalf("received %d first-use resolved slot updates, want 1 before Open Book", resolvedSlots)
					}
					t.Logf("held %s receipt, ACK sequence=%d, resolved slots=%d, Open Book hand=%d count=%d",
						tc.slot, sequence, resolvedSlots, tc.hand, opens)
				})
				if t.Failed() {
					break
				}
			}
		})
	}
}

func openBookHeldSlot(t *testing.T, p conformance.Packet, hand int32) (server.ItemStack, int32, bool) {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	menuSlot, inventorySlot := int16(36), int32(0)
	state := int32(-1)
	if hand == 1 {
		menuSlot, inventorySlot = 45, 40
	}
	switch p.ID {
	case server.IDPlayContainerSlot:
		window, a := r.VarInt()
		windowState, b := r.VarInt()
		slot, c := r.Short()
		if a != nil || b != nil || c != nil {
			t.Fatalf("invalid container slot header %x: %v %v %v", p.Data, a, b, c)
		}
		if window != 0 || slot != menuSlot {
			return server.ItemStack{}, -1, false
		}
		state = windowState
	case server.IDPlaySetPlayerInventory:
		slot, err := r.VarInt()
		if err != nil {
			t.Fatalf("invalid player inventory slot header %x: %v", p.Data, err)
		}
		if slot != inventorySlot {
			return server.ItemStack{}, -1, false
		}
	default:
		return server.ItemStack{}, -1, false
	}
	stack, err := readSlotBB(r)
	if err != nil || r.Remaining() != 0 {
		t.Fatalf("invalid held inventory update %#x/%x: %v", p.ID, p.Data, err)
	}
	return stack, state, true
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
