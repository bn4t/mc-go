package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestCreativeDropWireParity(t *testing.T) {
	const name = "CreativeDrop"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	stone := world.ItemIDs["stone"]
	itemEntity, _ := server.EntityTypeID("item")
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			assertPlayControlOutcome(t, peer, "")
			send := func(slot int16, count int32) {
				var body protocol.Buffer
				body.Short(slot)
				body.VarInt(count)
				if count > 0 {
					body.VarInt(stone)
					body.VarInt(0)
					body.VarInt(0)
				}
				sendChatWirePacket(t, peer, server.IDPlayCreativeSlotSB, body.Bytes())
			}
			assertItemAbsent := func() {
				t.Helper()
				for _, p := range capturePlayCommand(t, peer, `execute unless entity @e[type=minecraft:item] run tellraw @s "NO_CREATIVE_DROP"`) {
					if bytes.Contains(p.Data, []byte("NO_CREATIVE_DROP")) {
						return
					}
				}
				t.Fatal("item entity exists after an ignored creative request")
			}
			send(-1, 65)
			send(-1, 0)
			assertItemAbsent()
			capturePlayCommand(t, peer, "gamemode survival")
			send(-1, 3)
			assertItemAbsent()
			capturePlayCommand(t, peer, "gamemode creative")

			for _, slot := range []int16{-1, -2} {
				send(slot, 3)
				ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
				var entityID int32
				_, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					if p.ID != server.IDPlaySpawnEntity {
						return false
					}
					r := protocol.NewPacketReader(p.Data)
					id, errID := r.VarInt()
					_, errUUID := r.UUID()
					typ, errType := r.VarInt()
					if errID != nil || errUUID != nil || errType != nil || typ != itemEntity {
						return false
					}
					entityID = id
					return true
				})
				if err != nil {
					cancel()
					t.Fatalf("slot %d did not spawn an item: %v", slot, err)
				}
				var want protocol.Buffer
				want.VarInt(entityID)
				want.Byte(8)
				want.VarInt(7)
				want.VarInt(3)
				want.VarInt(stone)
				want.VarInt(0)
				want.VarInt(0)
				want.Byte(0xff)
				_, err = peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == server.IDPlayEntityMetadata && bytes.Equal(p.Data, want.Bytes())
				})
				cancel()
				if err != nil {
					t.Fatalf("slot %d did not send item metadata %x: %v", slot, want.Bytes(), err)
				}
			}
			assertPlayControlOutcome(t, peer, "")
		})
	}
}
