package blackbox

import (
	"context"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestCrafterSlotStateWireParity(t *testing.T) {
	const actorName, observerName = "CrafterState", "CrafterView"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"},
		map[string]string{"ops.json": opsJSONFor(actorName, observerName)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			actor := openChatTestPeer(t, target.addr, actorName)
			observer := openChatTestPeer(t, target.addr, observerName)
			for _, peer := range []*conformance.PlayClient{actor, observer} {
				capturePlayCommand(t, peer, "gamemode creative")
				capturePlayCommand(t, peer, "tp @s 0.5 -60 0.5 0 0", server.IDPlaySyncPos)
			}
			capturePlayCommand(t, actor, "setblock 1 -60 0 minecraft:crafter")
			open := func(peer *conformance.PlayClient) int32 {
				t.Helper()
				var hit protocol.Buffer
				hit.VarInt(0)
				hit.Position(1, -60, 0)
				hit.VarInt(1)
				hit.Float(0.5)
				hit.Float(1)
				hit.Float(0.5)
				hit.Bool(false)
				hit.Bool(false)
				hit.VarInt(1)
				sendChatWirePacket(t, peer, server.IDPlayUseItemOnSB, hit.Bytes())
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayOpenScreen })
				if err != nil {
					t.Fatal(err)
				}
				window, err := protocol.NewPacketReader(p.Data).VarInt()
				if err != nil || window <= 0 {
					t.Fatalf("invalid crafter window: %x", p.Data)
				}
				capturePlayCommand(t, peer, "version")
				return window
			}
			actorWindow, observerWindow := open(actor), open(observer)
			request := func(slot, window int32, state byte, wanted ...int16) {
				t.Helper()
				var b protocol.Buffer
				b.VarInt(slot)
				b.VarInt(window)
				b.Byte(state)
				sendChatWirePacket(t, actor, server.IDPlayContainerSlotStateChangedSB, b.Bytes())
				// The official server publishes block-entity menu changes on player ticks.
				time.Sleep(250 * time.Millisecond)
				for _, viewer := range []struct {
					peer   *conformance.PlayClient
					window int32
				}{{actor, actorWindow}, {observer, observerWindow}} {
					var got []int16
					for _, p := range capturePlayCommand(t, viewer.peer, "version", server.IDPlayContainerProperty) {
						if p.ID != server.IDPlayContainerProperty {
							continue
						}
						r := protocol.NewPacketReader(p.Data)
						id, idErr := r.VarInt()
						index, indexErr := r.Short()
						value, valueErr := r.Short()
						if idErr != nil || indexErr != nil || valueErr != nil || r.Remaining() != 0 || id != viewer.window || int32(index) != slot {
							t.Fatalf("%s unexpected property for slot %d in window %d: %x", viewer.peer.Username(), slot, viewer.window, p.Data)
						}
						got = append(got, value)
					}
					if !slices.Equal(got, wanted) {
						t.Errorf("%s slot %d window %d state %#x: property values %v, want %v", viewer.peer.Username(), slot, window, state, got, wanted)
					}
				}
			}
			request(2, actorWindow+10, 0)
			request(-1, actorWindow, 0)
			request(9, actorWindow, 0)
			request(2, actorWindow, 0, 1)
			request(2, actorWindow, 0)
			request(2, actorWindow, 0xff, 0)
			request(2, actorWindow, 1)
			capturePlayCommand(t, actor, "item replace block 1 -60 0 container.2 with minecraft:stone")
			request(2, actorWindow, 0)
			capturePlayCommand(t, actor, "item replace block 1 -60 0 container.2 with minecraft:air")
			capturePlayCommand(t, actor, "gamemode spectator")
			request(2, actorWindow, 0)
			capturePlayCommand(t, actor, "gamemode creative")
			request(2, actorWindow, 0, 1)
		})
	}
}
