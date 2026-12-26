//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestCreativeAirCountParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const inventory = "data get entity @s Inventory"
		d.command("scoreboard objectives add airTime minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock("airTime")
		for _, n := range []int32{1, 99, 100, 127, 128, 255, 2147483647} {
			for _, patch := range []bool{false, true} {
				d.command("item replace entity @s weapon.mainhand with oak_planks", "commands.item.entity.set.success.single")
				relData(t, d, inventory, `[{count: 1, Slot: 0b, id: "minecraft:oak_planks"}]`)
				var b protocol.Buffer
				b.Short(36)
				b.VarInt(n)
				b.VarInt(0)
				if patch {
					b.Raw([]byte{1, 0, 1, 1, 2})
				} else {
					b.Raw([]byte{0, 0})
				}
				sendChatWirePacket(t, d.peer, server.IDPlayCreativeSlotSB, b.Bytes())
				d.waitPlayerFrames("airTime", 3)
				relReplies(t, d, "data get entity @s SelectedItem", "arguments.nbtpath.nothing_found")
				relData(t, d, inventory, "[]")
			}
		}
	})
}
