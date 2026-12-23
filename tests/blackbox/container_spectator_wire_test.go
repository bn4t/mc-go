//go:build blackbox

package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestSpectatorContainerClickWireParity(t *testing.T) {
	const name = "SpectatorClick"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "gamemode creative")
			capturePlayCommand(t, peer, "tp @s 0.5 -60 0.5 0 0", server.IDPlaySyncPos)
			capturePlayCommand(t, peer, `setblock 1 -60 0 minecraft:chest{Items:[{Slot:0b,id:"minecraft:diamond",count:2}]}`)
			capturePlayCommand(t, peer, "item replace entity @s hotbar.0 with minecraft:stone 3")
			var tx int32
			// The block query follows the click on the packet owner, including when
			// the requested window is not open and no inventory packet should arrive.
			collect := func() []conformance.Packet {
				t.Helper()
				tx++
				var q protocol.Buffer
				q.VarInt(tx)
				q.Position(1, -60, 0)
				sendChatWirePacket(t, peer, server.IDPlayBlockEntityTagQuerySB, q.Bytes())
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				var out []conformance.Packet
				for {
					p, err := peer.ReadPacket(ctx)
					if err != nil || p.ID == server.IDPlayDisconnect {
						t.Fatalf("query %d: packet %#x, error %v", tx, p.ID, err)
					}
					switch p.ID {
					case server.IDPlayTagQueryCB:
						r := protocol.NewPacketReader(p.Data)
						id, err := r.VarInt()
						if err != nil || id != tx || r.Remaining() < 2 {
							t.Fatalf("missing chest query %d: %x", tx, p.Data)
						}
						return out
					case server.IDPlayContainerContent, server.IDPlayContainerSlot, server.IDPlaySetCarriedItem:
						out = append(out, p)
					}
				}
			}
			click := func(win, state int32, slot int16, mode int32) []conformance.Packet {
				t.Helper()
				var b protocol.Buffer
				b.VarInt(win)
				b.VarInt(state)
				b.Short(slot)
				b.Byte(0)
				b.VarInt(mode)
				b.VarInt(0)
				b.Bool(false)
				sendChatWirePacket(t, peer, server.IDPlayClickContainerSB, b.Bytes())
				return collect()
			}
			snapshot := func(label string, packets []conformance.Packet, win, state int32) int32 {
				t.Helper()
				if len(packets) != 1 || packets[0].ID != server.IDPlayContainerContent {
					t.Fatalf("%s: want one full snapshot, got %+v", label, packets)
				}
				r := protocol.NewPacketReader(packets[0].Data)
				id, e1 := r.VarInt()
				rev, e2 := r.VarInt()
				size, e3 := r.VarInt()
				count, hotbar := int32(46), int32(36)
				if win != 0 {
					count, hotbar = 63, 54
				}
				if e1 != nil || e2 != nil || e3 != nil || id != win || size != count || rev < 0 || rev > 32767 || state >= 0 && rev != state {
					t.Fatalf("%s: window/state/size %d/%d/%d, want %d/%d/%d", label, id, rev, size, win, state, count)
				}
				for i := int32(0); i <= size; i++ { // last stack is the cursor
					it, err := readSlotBB(r)
					want := server.ItemStack{}
					if i == hotbar {
						want = server.ItemStack{ID: world.ItemIDs["stone"], Count: 3}
					}
					if win != 0 && i == 0 {
						want = server.ItemStack{ID: world.ItemIDs["diamond"], Count: 2}
					}
					if err != nil || stackKey(it) != stackKey(want) {
						t.Fatalf("%s: stack %d = %s, want %s, error %v", label, i, stackKey(it), stackKey(want), err)
					}
				}
				if r.Remaining() != 0 {
					t.Fatalf("%s: trailing bytes %d", label, r.Remaining())
				}
				return rev
			}
			for _, win := range []int32{0, 1} {
				t.Logf("window %d", win)
				var state int32
				var slot int16
				if win == 0 {
					slot = 36
					state = snapshot("inventory", click(0, 30000, 10, 0), 0, -1)
				} else {
					capturePlayCommand(t, peer, "gamemode creative")
					var use protocol.Buffer
					use.VarInt(0)
					use.Position(1, -60, 0)
					use.VarInt(1)
					use.Float(0.5)
					use.Float(1)
					use.Float(0.5)
					use.Bool(false)
					use.Bool(false)
					use.VarInt(1)
					sendChatWirePacket(t, peer, server.IDPlayUseItemOnSB, use.Bytes())
					state = snapshot("opened chest", collect(), win, 1)
				}
				movingBorderReply(t, capturePlayCommand(t, peer, "gamemode spectator"), "commands.gamemode.success.self")
				if packets := click(1-win, state, slot, 0); len(packets) != 0 {
					t.Fatalf("inactive window got %+v", packets)
				}
				state = snapshot("pickup", click(win, state, slot, 0), win, (state+1)&32767)
				snapshot("stale quick move", click(win, state-1, slot, 1), win, (state+1)&32767)
			}
		})
	}
}
