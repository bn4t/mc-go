package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPlayerInventoryInitialStateWireParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, nil, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, "InventoryState")
			var packet conformance.Packet
			for _, p := range peer.InitialPackets() {
				if p.ID == server.IDPlayContainerContent {
					packet = p
					break
				}
			}
			if packet.Data == nil {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				var err error
				packet, err = peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayContainerContent })
				if err != nil {
					t.Fatal(err)
				}
			}
			r := protocol.NewPacketReader(packet.Data)
			window, e1 := r.VarInt()
			state, e2 := r.VarInt()
			slots, e3 := r.VarInt()
			if e1 != nil || e2 != nil || e3 != nil || window != 0 || slots != 46 {
				t.Fatalf("invalid joined inventory window=%d state=%d slots=%d; header errors %v %v %v", window, state, slots, e1, e2, e3)
			}
			if state != 1 {
				t.Errorf("joined inventory state=%d, want 1", state)
			}
			for i := int32(0); i <= slots; i++ {
				item, err := readSlotBB(r)
				if err != nil || !item.Empty() {
					t.Fatalf("join inventory empty slot or cursor %d: item %+v error %v", i, item, err)
				}
			}
			if r.Remaining() != 0 {
				t.Fatalf("join inventory has %d trailing bytes", r.Remaining())
			}
		})
	}
}

func TestContainerInitialStateWireParity(t *testing.T) {
	const name = "WindowStateWire"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "gamemode creative")
			capturePlayCommand(t, peer, "tp @s 0.5 -60 0.5 0 0", server.IDPlaySyncPos)
			for i, block := range []string{"chest", "ender_chest", "crafting_table", "furnace", "hopper", "anvil", "stonecutter", "crafter"} {
				capturePlayCommand(t, peer, "setblock 1 -60 0 minecraft:"+block)
				var hit protocol.Buffer
				hit.VarInt(0)
				hit.Position(1, -60, 0)
				hit.VarInt(1)
				hit.Float(0.5)
				hit.Float(1)
				hit.Float(0.5)
				hit.Bool(false)
				hit.Bool(false)
				hit.VarInt(int32(i + 1))
				sendChatWirePacket(t, peer, server.IDPlayUseItemOnSB, hit.Bytes())
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				var window int32
				for {
					p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
						return p.ID == server.IDPlayOpenScreen || p.ID == server.IDPlayContainerContent || p.ID == server.IDPlayDisconnect
					})
					if err != nil || p.ID == server.IDPlayDisconnect {
						cancel()
						t.Fatalf("%s lost the %s opening, last packet %#x: %v", target.addr, block, p.ID, err)
					}
					r := protocol.NewPacketReader(p.Data)
					id, err := r.VarInt()
					if err != nil {
						cancel()
						t.Fatalf("%s invalid %s opening packet: %x", target.addr, block, p.Data)
					}
					if p.ID == server.IDPlayOpenScreen {
						window = id
						continue
					}
					if id == 0 {
						continue
					}
					state, err := r.VarInt()
					if err != nil || id != window || state != 1 {
						t.Errorf("%s %s initial contents window=%d state=%d, want window=%d state=1: %v", target.addr, block, id, state, window, err)
					}
					break
				}
				cancel()
				var close protocol.Buffer
				close.VarInt(window)
				sendChatWirePacket(t, peer, server.IDPlayCloseContainerSB, close.Bytes())
			}
		})
	}
}
