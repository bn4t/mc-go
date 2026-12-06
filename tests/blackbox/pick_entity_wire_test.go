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

func TestPickEntityWireParity(t *testing.T) {
	const name = "PickNearbyProbe"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			var previousState int32
			for _, packet := range peer.InitialPackets() {
				if packet.ID == server.IDPlayContainerContent {
					reader := protocol.NewPacketReader(packet.Data)
					window, windowErr := reader.VarInt()
					state, stateErr := reader.VarInt()
					if windowErr == nil && stateErr == nil && window == 0 {
						previousState = state
					}
				}
			}
			capturePlayCommand(t, peer, "gamemode creative")
			capturePlayCommand(t, peer, "setblock 0 69 0 stone")
			capturePlayCommand(t, peer, "tp @s 0.5 70 0.5 0 0", server.IDPlaySyncPos)
			if err := peer.Move(.5, 70, .5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			capturePlayCommand(t, peer, "list")

			wait := func(match func(conformance.Packet) bool) conformance.Packet {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				p, err := peer.WaitPacket(ctx, match)
				if err != nil {
					t.Fatalf("waiting for entity pick packet: %v", err)
				}
				return p
			}
			pick := func(entity int32, flag byte, slot byte) {
				t.Helper()
				var body protocol.Buffer
				body.VarInt(entity)
				body.Byte(flag)
				sendChatWirePacket(t, peer, server.IDPlayPickItemFromEntitySB, body.Bytes())
				if p := wait(func(p conformance.Packet) bool { return p.ID == server.IDPlaySetHeldItemCB }); !bytes.Equal(p.Data, []byte{slot}) {
					t.Fatalf("held slot body %x, want %02x", p.Data, slot)
				}
			}
			var pig int32
			for i, sample := range []struct {
				kind, nbt string
				stack     []byte
				displayed bool
			}{
				{"pig", "{NoAI:1b,NoGravity:1b}", []byte{1, 0x89, 9, 0, 0}, false},
				{"armor_stand", "{NoGravity:1b,ShowArms:1b}", []byte{1, 0x84, 0x0a, 0, 0}, false},
				{"item_frame", "{Fixed:1b,Facing:1b}", []byte{1, 0xe6, 9, 0, 0}, false},
				{"glow_item_frame", "{Fixed:1b,Facing:1b}", []byte{1, 0xe7, 9, 0, 0}, false},
				{"item_frame", `{Fixed:1b,Facing:1b,Item:{id:"minecraft:diamond",count:4}}`, []byte{1, 0x9e, 7, 0, 0}, true},
				{"oak_boat", "{NoGravity:1b}", []byte{1, 0xfb, 6, 0, 0}, false},
				{"bamboo_chest_raft", "{NoGravity:1b}", []byte{1, 0x8e, 7, 0, 0}, false},
				{"spawner_minecart", "{NoGravity:1b}", []byte{1, 0xf2, 6, 0, 0}, false},
				{"end_crystal", "{ShowBottom:0b}", []byte{1, 0xa0, 0x0a, 0, 0}, false},
			} {
				if err := peer.Command("summon " + sample.kind + " 1.5 70 0.5 " + sample.nbt); err != nil {
					t.Fatal(err)
				}
				kind, _ := server.EntityTypeID(sample.kind)
				var entity int32
				wait(func(p conformance.Packet) bool {
					if p.ID != server.IDPlaySpawnEntity {
						return false
					}
					r := protocol.NewPacketReader(p.Data)
					id, _ := r.VarInt()
					_, _ = r.UUID()
					got, err := r.VarInt()
					if err != nil || got != kind {
						return false
					}
					entity = id
					return true
				})
				if i == 0 {
					pig = entity
				}
				if sample.displayed {
					wait(func(p conformance.Packet) bool {
						if p.ID != server.IDPlayEntityMetadata {
							return false
						}
						r := protocol.NewPacketReader(p.Data)
						id, err := r.VarInt()
						if err != nil || id != entity {
							return false
						}
						index, err := r.Byte()
						if err == nil && index == 8 {
							serializer, _ := r.VarInt()
							if serializer != 12 {
								t.Fatalf("frame direction serializer %d, want 12", serializer)
							}
							_, _ = r.VarInt()
							index, err = r.Byte()
						}
						if err != nil || index != 9 {
							return false
						}
						serializer, err := r.VarInt()
						stack, readErr := r.Read(len(sample.stack))
						if err != nil || serializer != 7 || readErr != nil || !bytes.Equal(stack, sample.stack) {
							t.Fatalf("displayed frame item metadata %x, want serializer 7 and stack %x", p.Data, sample.stack)
						}
						return true
					})
				}
				pick(entity, 0, byte(i))
				packet := wait(func(p conformance.Packet) bool { return p.ID == server.IDPlayContainerSlot })
				r := protocol.NewPacketReader(packet.Data)
				window, windowErr := r.VarInt()
				state, stateErr := r.VarInt()
				slot, slotErr := r.Short()
				stack, stackErr := r.Read(r.Remaining())
				if windowErr != nil || stateErr != nil || slotErr != nil || stackErr != nil ||
					window != 0 || state != previousState+1 || slot != int16(36+i) || !bytes.Equal(stack, sample.stack) {
					t.Fatalf("%s pick slot body %x, want window zero, state ID %d, slot %d and stack %x",
						sample.kind, packet.Data, previousState+1, 36+i, sample.stack)
				}
				previousState = state
			}
			pick(pig, 0xff, 0)
			for _, p := range capturePlayCommand(t, peer, "list", server.IDPlayContainerSlot) {
				if p.ID == server.IDPlayContainerSlot {
					t.Fatalf("reselecting the existing spawn egg changed a slot: %x", p.Data)
				}
			}
		})
	}
}
