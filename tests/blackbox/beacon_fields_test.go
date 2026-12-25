//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/server"
)

// Decode both optional registry entries even when the player has no
// open menu. The 26.2 mob-effect registry runs from speed (0) to
// breath_of_the_nautilus (39). Menu permission checks happen later.
func TestBeaconPacketFieldsParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()
	const prefix = "Internal Exception: io.netty.handler.codec.DecoderException: "
	const name = "serverbound/minecraft:set_beacon"
	const bad = prefix + "Failed to decode packet '" + name + "'"
	const extra = prefix + "java.io.IOException: Packet play/" + name + " (ServerboundSetBeaconPacket) was larger than I expected, found 2 bytes extra whilst reading packet " + name
	cases := []struct {
		label   string
		body    []byte
		problem string
	}{
		{"none", []byte{0, 0}, ""},
		{"primary_last", []byte{2, 39, 0}, ""},
		{"secondary_last", []byte{0, 0x80, 39}, ""},
		{"both_nonzero", []byte{0xff, 0x80, 0, 0x42, 0x89, 0}, ""},
		{"five_byte_zero", []byte{1, 0x80, 0x80, 0x80, 0x80, 0, 0}, ""},
		{"empty", nil, bad},
		{"primary_missing", []byte{1}, bad},
		{"primary_truncated", []byte{1, 0x80}, bad},
		{"second_flag_missing", []byte{1, 0}, bad},
		{"secondary_missing", []byte{0, 1}, bad},
		{"secondary_truncated", []byte{1, 0, 1, 0x80}, bad},
		{"primary_past_end", []byte{1, 40, 0}, bad},
		{"secondary_past_end", []byte{1, 0, 1, 40}, bad},
		{"negative_primary", []byte{1, 255, 255, 255, 255, 15, 0}, bad},
		{"negative_secondary", []byte{0, 1, 255, 255, 255, 255, 15}, bad},
		{"primary_oversized", []byte{1, 128, 128, 128, 128, 128, 0, 0}, bad},
		{"secondary_oversized", []byte{0, 1, 128, 128, 128, 128, 128, 0}, bad},
		{"trailing", []byte{1, 0, 1, 9, 1, 2}, extra},
	}
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			for i, tc := range cases {
				t.Run(tc.label, func(t *testing.T) {
					peer := openChatTestPeer(t, host.addr, fmt.Sprintf("Select%d", i))
					defer peer.Close()
					sendChatWirePacket(t, peer, server.IDPlaySetBeaconSB, tc.body)
					assertPlayControlOutcome(t, peer, tc.problem)
				})
			}
		})
	}
}

// Selections belong to an existing menu. Changing game mode after
// depositing the payment does not cancel the menu or revoke the choice.
func TestBeaconPaidSpectatorParity(t *testing.T) {
	withBeaconPairBB(t, "iron_block", func(p *beaconPairBB) {
		a, b := p.a, p.b
		p.open(a, 1, 4)
		p.open(b, 1, 4)
		p.take()
		p.pay(4)
		p.gesture(a, 1, 0, 0, "s1=4")
		a.command("gamemode spectator @s", "commands.gamemode.success.self")
		p.expect("mode change", nil, nil)
		// Nonzero presence flags and a redundant VarInt byte still select
		// effect zero twice. The two clients see a single shared sound.
		sendChatWirePacket(a.t, a.peer, server.IDPlaySetBeaconSB, []byte{0xff, 0x80, 0, 0x42, 0})
		p.expect("spectator confirms", []string{"sound=156", "s0=0", "p1=1", "p2=1"}, []string{"sound=156", "p1=1", "p2=1"})
		p.checkBlock(4, "speed", "speed")
		p.close(a)
		p.close(b)
	})
}
