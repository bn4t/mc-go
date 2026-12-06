package blackbox

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestContainerClickFramingParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	const packet = "serverbound/minecraft:container_click"
	const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
	const failed = decoder + "Failed to decode packet '" + packet + "'"
	const trailing = decoder + "java.io.IOException: Packet play/" + packet + " (ServerboundContainerClickPacket) was larger than I expected, found 1 bytes extra whilst reading packet " + packet
	var header protocol.Buffer
	header.VarInt(120)
	header.VarInt(0)
	header.Short(0)
	header.Byte(0)

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range []struct {
				name   string
				fields []byte
				detail string
			}{
				{"missing_mode", nil, failed},
				{"missing_predictions", []byte{0}, failed},
				{"missing_carried", []byte{0, 0}, failed},
				{"empty_predictions", []byte{0, 0, 0}, ""},
				{"unrecognized_mode", []byte{7, 0, 0}, ""},
				{"hashed_carried", []byte{0, 0, 0xff, 1, 1, 1, 0, 0x12, 0x34, 0x56, 0x78, 0}, ""},
				{"hashed_carried_large_count", []byte{0, 0, 1, 1, 0x80, 1, 0, 0}, ""},
				{"hashed_carried_zero_count", []byte{0, 0, 1, 1, 0, 0, 0}, ""},
				{"repeated_component_ids", []byte{0, 0, 1, 1, 1, 2, 0, 0, 0, 0, 1, 0, 0, 0, 0, 2, 2, 0, 0}, ""},
				{"truncated_hash", []byte{0, 0, 1, 1, 1, 1, 0, 0x12, 0x34}, failed},
				{"oversized_prediction_map", []byte{0, 0x81, 1, 0}, failed},
				{"trailing", []byte{0, 0, 0, 0}, trailing},
			} {
				t.Run(tc.name, func(t *testing.T) {
					peer := openChatTestPeer(t, target.addr, "ClickFraming")
					var body protocol.Buffer
					body.Raw(header.Bytes())
					body.Raw(tc.fields)
					sendChatWirePacket(t, peer, server.IDPlayClickContainerSB, body.Bytes())
					assertPlayControlOutcome(t, peer, tc.detail)
				})
			}
		})
	}
}
