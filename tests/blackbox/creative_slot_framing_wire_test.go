package blackbox

import (
	"math"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestCreativeSlotFramingWireParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	makeBody := func(slot int16, count, item int32) []byte {
		var body protocol.Buffer
		body.Short(slot)
		body.VarInt(count)
		if count > 0 {
			body.VarInt(item)
			body.VarInt(0)
			body.VarInt(0)
		}
		return body.Bytes()
	}
	const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
	const packet = "serverbound/minecraft:set_creative_mode_slot"
	const invalid = decoder + "Failed to decode packet '" + packet + "'"
	const trailing = decoder + "java.io.IOException: Packet play/" + packet + " (ServerboundSetCreativeModeSlotPacket) was larger than I expected, found 1 bytes extra whilst reading packet " + packet
	stone := world.ItemIDs["stone"]
	var customLimit protocol.Buffer
	customLimit.Short(36)
	customLimit.VarInt(1)
	customLimit.VarInt(stone)
	customLimit.VarInt(1)
	customLimit.VarInt(0)
	customLimit.VarInt(1) // minecraft:max_stack_size in the 26.2 report
	customLimit.VarInt(1)
	customLimit.VarInt(16)
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range []struct {
				name string
				body []byte
				want string
			}{
				{"empty", makeBody(36, 0, 0), ""},
				{"negative_count", makeBody(36, -1, 0), ""},
				{"absent_slot_index", nil, invalid},
				{"partial_slot_index", []byte{0}, invalid},
				{"short", []byte{0, 36}, invalid},
				{"trailing", append(makeBody(36, 0, 0), 0), trailing},
				{"unknown_item", makeBody(36, 1, math.MaxInt32), invalid},
				{"unknown_item_in_negative_slot", makeBody(-1, 1, math.MaxInt32), invalid},
				{"maximum_stack", makeBody(36, 64, stone), ""},
				{"oversize_stack", makeBody(36, 65, stone), ""},
				{"custom_stack_limit", customLimit.Bytes(), ""},
			} {
				t.Run(tc.name, func(t *testing.T) {
					peer := openChatTestPeer(t, target.addr, "CreativeBody")
					sendChatWirePacket(t, peer, server.IDPlayCreativeSlotSB, tc.body)
					assertPlayControlOutcome(t, peer, tc.want)
				})
			}
		})
	}
}
