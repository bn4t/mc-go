package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestBeeOccupantLiveReleaseParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("HiveRelease")}, nil)
	defer targets.cleanup()

	const disguisedChat = 0x21
	for _, target := range []struct{ name, address string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.address, "HiveRelease")
			query := func(t *testing.T, condition string) {
				t.Helper()
				const marker = "HIVE_LIVE_MATCH"
				var lines []string
				for _, packet := range capturePlayCommand(t, peer, "execute "+condition+" run say "+marker, disguisedChat) {
					lines = append(lines, fmt.Sprintf("%#x:%s", packet.ID, packet.Data))
				}
				if !structureSaidBB(lines, marker) {
					t.Fatalf("missing typed marker for %s", condition)
				}
			}
			for _, command := range []string{
				"gamemode survival @s",
				"tp @s 13.5 -60.0 12.5 90 0",
				"setblock 12 -60 12 minecraft:bee_nest[facing=east,honey_level=5]",
				`data merge block 12 -60 12 {bees:[{entity_data:{id:"minecraft:bee",Tags:["Cedar"],CustomName:"Cedar",Silent:1b,HasNectar:1b},ticks_in_hive:0,min_ticks_in_hive:9999},{entity_data:{id:"minecraft:bee",Tags:["Birch"],CustomName:{text:"Birch",color:"gold"},NoGravity:1b},ticks_in_hive:0,min_ticks_in_hive:9999}]}`,
				"item replace entity @s hotbar.0 with minecraft:diamond_axe",
			} {
				capturePlayCommand(t, peer, command)
			}
			if err := peer.Move(13.5, -60, 12.5, 90, 0, true); err != nil {
				t.Fatal(err)
			}
			query(t, `if data entity @s {Pos:[13.5d,-60.0d,12.5d],OnGround:1b} if items entity @s weapon.mainhand minecraft:diamond_axe`)
			query(t, `if data block 12 -60 12 {bees:[{entity_data:{id:"minecraft:bee",Tags:["Cedar"],CustomName:"Cedar",Silent:1b,HasNectar:1b}},{entity_data:{id:"minecraft:bee",Tags:["Birch"],CustomName:{text:"Birch",color:"gold"},NoGravity:1b}}]} unless entity @e[type=minecraft:bee]`)
			dig := func(action, sequence int32) {
				t.Helper()
				var payload protocol.Buffer
				payload.VarInt(action)
				payload.Position(12, -60, 12)
				payload.Byte(5)
				payload.VarInt(sequence)
				sendChatWirePacket(t, peer, server.IDPlayPlayerActionSB, payload.Bytes())
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				packet, err := peer.WaitPacket(ctx, func(packet conformance.Packet) bool {
					return packet.ID == server.IDPlayBlockChangedAck
				})
				if err != nil {
					t.Fatalf("wait for mining acknowledgement %d: %v", sequence, err)
				}
				r := protocol.NewPacketReader(packet.Data)
				if got, err := r.VarInt(); err != nil || got != sequence || r.Remaining() != 0 {
					t.Fatalf("invalid mining acknowledgement %x, want sequence %d", packet.Data, sequence)
				}
			}
			dig(0, 10)
			time.Sleep(350 * time.Millisecond)
			dig(2, 11)
			query(t, "if block 12 -60 12 minecraft:air")
			t.Run("literal_occupant", func(t *testing.T) {
				query(t, `if entity @e[type=minecraft:bee,tag=Cedar,nbt={CustomName:"Cedar",Silent:1b,HasNectar:1b}]`)
			})
			t.Run("styled_occupant", func(t *testing.T) {
				query(t, `if entity @e[type=minecraft:bee,tag=Birch,nbt={CustomName:{text:"Birch",color:"gold"},NoGravity:1b,HasNectar:0b}]`)
			})
		})
	}
}
