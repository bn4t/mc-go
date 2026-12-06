package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestItemUseFramingWireParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, nil, nil)
	defer targets.cleanup()
	const decode = "Internal Exception: io.netty.handler.codec.DecoderException: "
	useOn := func(face int32) []byte {
		var body protocol.Buffer
		body.VarInt(1)
		body.Position(-1, 70, 1)
		body.VarInt(face)
		body.Float(0.5)
		body.Float(1)
		body.Float(0.5)
		body.Byte(0xff)
		body.Byte(0x02)
		body.VarInt(300)
		return body.Bytes()
	}
	var use protocol.Buffer
	use.VarInt(1)
	use.VarInt(300)
	use.Float(45)
	use.Float(-12)
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, shape := range []struct {
				id          int32
				name, class string
				valid, bad  []byte
			}{
				{server.IDPlayUseItemSB, "use_item", "ServerboundUseItemPacket", use.Bytes(), nil},
				{server.IDPlayUseItemOnSB, "use_item_on", "ServerboundUseItemOnPacket", useOn(1), useOn(6)},
			} {
				packet := "serverbound/minecraft:" + shape.name
				failed := decode + "Failed to decode packet '" + packet + "'"
				trailing := fmt.Sprintf("%sjava.io.IOException: Packet play/%s (%s) was larger than I expected, found 1 bytes extra whilst reading packet %s", decode, packet, shape.class, packet)
				for _, tc := range []struct {
					name, detail string
					body         []byte
				}{
					{"short", failed, shape.valid[:len(shape.valid)-1]},
					{"trailing", trailing, append(append([]byte(nil), shape.valid...), 0)},
					{"invalid_direction", failed, shape.bad},
					{"valid", "", shape.valid},
				} {
					if tc.body == nil {
						continue
					}
					t.Run(shape.name+"/"+tc.name, func(t *testing.T) {
						peer := openChatTestPeer(t, target.addr, "UseFraming")
						sendChatWirePacket(t, peer, shape.id, tc.body)
						assertPlayControlOutcome(t, peer, tc.detail)
					})
				}
			}
		})
	}
}
