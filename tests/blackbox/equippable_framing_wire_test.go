//go:build blackbox

package blackbox

import (
	"encoding/hex"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestCreativeComponentFramingParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
	const packet = "serverbound/minecraft:set_creative_mode_slot"
	const invalid = decoder + "Failed to decode packet '" + packet + "'"
	const trailing = decoder + "java.io.IOException: Packet play/" + packet + " (ServerboundSetCreativeModeSlotPacket) was larger than I expected, found 1 bytes extra whilst reading packet " + packet
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			// Each fixture starts with a count and item ID, then the complete
			// length-prefixed patch. Extra bytes after the patch are an error.
			for _, tc := range []struct{ name, raw, want string }{
				{"weapon_no_cost", "010101001d050000000000", ""},
				{"weapon_base", "010101001d05013f800000", ""},
				{"weapon_pad", "010101001d06023f80000000", ""},
				{"weapon_negative", "010101001d09ffffffff0f00000000", invalid},
				{"weapon_short", "010101001d0401000000", invalid},
				{"weapon_duration_neg", "010101001d0501bf800000", invalid},
				{"weapon_duration_neg_zero", "010101001d050180000000", invalid},
				{"weapon_duration_nan", "010101001d05017fc00000", invalid},
				{"weapon_duration_infinity", "010101001d05017f800000", invalid},
				{"weapon_duration_neginf", "010101001d0501ff800000", invalid},
				{"weapon_duration_subnormal", "010101001d050100000001", ""},
				{"weapon_overridden", "010102001d09ffffffff0f000000001d05013f800000", ""},
				{"weapon_removed", "010101011d0501bf8000001d", ""},
				{"weapon_sticky", "01ce0701001d05023f800000", ""},
				{"default", "01010100200c07470000000101010000a40b", ""},
				{"slot_eight", "01010100200c08470000000101010000a40b", ""},
				{"slot_minus_one", "010101002010ffffffff0f470000000101010000a40b", ""},
				{"short_flags", "0101010020080747000000010101", invalid},
				{"extra", "01010100200d07470000000101010000a40b01", ""},
				{"unknown_sound", "01010100200e07ffff030000000101010000a40b", invalid},
				{"direct_sound", "010101002017070009646f636b3a62656c6c000000000101010000a40b", ""},
				{"entity_set", "01010100200f07470000010342420101010000a40b", ""},
				{"unknown_type", "01010100200f07470000010280020101010000a40b", invalid},
				{"unknown_tag", "01010100201707470000010009646f636b3a666973680101010000a40b", invalid},
				{"short_asset", "01010100200707470105426179", invalid},
				{"invalid_asset", "0101010020100747010342617900000101010000a40b", invalid},
				{"flag_two", "01010100200c07470000000201010000a40b", ""},
				{"zero_set", "01010100200d0747000001010101010000a40b", ""},
				{"shear_sound", "01010100200d07470000000101010000ffff03", invalid},
				{"one", "0101010013010b", ""},
				{"padded_cost", "0101010013020bff", ""},
				{"padded_cost_and_name", "0101020013030bff000c0101", ""},
				{"padded_equip_and_cost", "01010200200e07470000000101010000a40b80ff130107", ""},
				{"short_cost", "010101001300", invalid},
				{"short_while_next", "0101020013000c0101", invalid},
				{"short_equip_cost", "01010200200b07470000000101010000a4130107", invalid},
				{"short_outer", "0101010013020b", invalid},
				{"tail", "0101010013010bff", trailing},
				{"double_cost", "0101020013010b13010c", ""},
				{"double_remove", "010100021313", ""},
				{"both_cost", "0101010113010b13", ""},
				{"double_equip", "01010200200c07470000000101010000a40b200c01470000000101010000a40b", ""},
				{"nonexistent_tag", "01010100201c0747000001000e6d696e6563726166743a666973680101010000a40b", invalid},
				{"negative_repair_cost", "010101001305ffffffff0f", invalid},
				{"double_charge_obsolete", "010102001305ffffffff0f130102", ""},
				{"equipped_then_removed", "01010101200c07470000000101010000a40b20", ""},
				{"triple_var", "01010300130101130102130103", ""},
				{"two_rem_add", "010101021301021313", ""},
				{"three_with_pad", "0101030013020aff130101130107", ""},
			} {
				t.Run(tc.name, func(t *testing.T) {
					payload, err := hex.DecodeString(tc.raw)
					if err != nil {
						t.Fatal(err)
					}
					peer := openChatTestPeer(t, target.addr, "EquipBody")
					var b protocol.Buffer
					b.Short(36)
					b.Raw(payload)
					sendChatWirePacket(t, peer, server.IDPlayCreativeSlotSB, b.Bytes())
					assertPlayControlOutcome(t, peer, tc.want)
				})
			}
		})
	}
}
