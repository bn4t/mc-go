package blackbox

import (
	"slices"
	"strings"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestStructureBlockEditFramingWireParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	encode := func(metadata string) []byte {
		var body protocol.Buffer
		body.Position(0, 0, 0)
		body.VarInt(0)
		body.VarInt(0)
		body.String("")
		body.Raw([]byte{0x7f, 0x80, 49, 0x7f, 0x80, 49})
		body.VarInt(0)
		body.VarInt(0)
		body.String(metadata)
		body.Float(2)
		body.VarLong(-123456789012345)
		body.Byte(0xff)
		return body.Bytes()
	}
	good := encode(strings.Repeat("😀", 64))
	invalidOrdinal := func(offset int, value byte) []byte {
		body := slices.Clone(good)
		body[offset] = value
		return body
	}
	const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
	const packet = "serverbound/minecraft:set_structure_block"
	const invalid = decoder + "Failed to decode packet '" + packet + "'"
	const trailing = decoder + "java.io.IOException: Packet play/" + packet + " (ServerboundSetStructureBlockPacket) was larger than I expected, found 1 bytes extra whilst reading packet " + packet
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range []struct {
				name string
				body []byte
				want string
			}{
				{"valid", good, ""},
				{"short", good[:len(good)-1], invalid},
				{"trailing", append(slices.Clone(good), 0), trailing},
				{"action", invalidOrdinal(8, 4), invalid},
				{"mode", invalidOrdinal(9, 4), invalid},
				{"mirror", invalidOrdinal(17, 3), invalid},
				{"rotation", invalidOrdinal(18, 4), invalid},
				{"metadata_length", encode(strings.Repeat("😀", 65)), invalid},
			} {
				t.Run(tc.name, func(t *testing.T) {
					peer := openChatTestPeer(t, target.addr, "StructureBody")
					sendChatWirePacket(t, peer, server.IDPlaySetStructureBlockSB, tc.body)
					assertPlayControlOutcome(t, peer, tc.want)
				})
			}
		})
	}
}
