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

func TestTakeItemEntityWireParity(t *testing.T) {
	const op = "PickupWire"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(op)}, nil)
	defer targets.cleanup()
	itemType, _ := server.EntityTypeID("item")
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, op)
			capturePlayCommand(t, peer, "gamemode survival")
			if err := peer.Command(`summon minecraft:item ~ ~ ~ {Item:{id:"minecraft:diamond",count:3},PickupDelay:0s}`); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			var itemID int32
			_, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				if p.ID != server.IDPlaySpawnEntity {
					return false
				}
				r := protocol.NewPacketReader(p.Data)
				id, errID := r.VarInt()
				_, errUUID := r.UUID()
				typ, errType := r.VarInt()
				if errID != nil || errUUID != nil || errType != nil || typ != itemType {
					return false
				}
				itemID = id
				return true
			})
			if err != nil {
				t.Fatalf("item spawn: %v", err)
			}
			var wantPickup, wantRemoval protocol.Buffer
			wantPickup.VarInt(itemID)
			wantPickup.VarInt(peer.EntityID)
			wantPickup.VarInt(3)
			wantRemoval.VarInt(1)
			wantRemoval.VarInt(itemID)
			p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == server.IDPlayTakeItem ||
					(p.ID == server.IDPlayRemoveEntity && bytes.Equal(p.Data, wantRemoval.Bytes()))
			})
			if err != nil || p.ID != server.IDPlayTakeItem || !bytes.Equal(p.Data, wantPickup.Bytes()) {
				t.Fatalf("pickup = packet %#x, body %x, error %v, want %x", p.ID, p.Data, err, wantPickup.Bytes())
			}
			if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == server.IDPlayRemoveEntity && bytes.Equal(p.Data, wantRemoval.Bytes())
			}); err != nil {
				t.Fatalf("item removal after pickup: %v", err)
			}
		})
	}
}
