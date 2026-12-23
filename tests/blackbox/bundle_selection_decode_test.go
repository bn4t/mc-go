package blackbox

import (
	"fmt"
	"math"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestBundleSelectionIndexWireParity(t *testing.T) {
	hosts := requireBlackbox(t)
	defer hosts.cleanup()
	const detail = "Internal Exception: io.netty.handler.codec.DecoderException: Failed to decode packet 'serverbound/minecraft:bundle_item_selected'"
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		for i, tc := range []struct {
			slot, index int32
			extra       bool
		}{
			{36, -2, false}, {-1, math.MinInt32, false}, {math.MaxInt32, -2, true},
		} {
			t.Run(fmt.Sprintf("%s/%d/slot%d", host.name, tc.index, tc.slot), func(t *testing.T) {
				c := openChatTestPeer(t, host.addr, fmt.Sprintf("BadSelect%d", i))
				var b protocol.Buffer
				b.VarInt(tc.slot)
				b.VarInt(tc.index)
				if tc.extra {
					b.Byte(0)
				}
				sendChatWirePacket(t, c, server.IDPlayBundleItemSelectedSB, b.Bytes())
				assertPlayControlOutcome(t, c, detail)
			})
		}
	}
}
