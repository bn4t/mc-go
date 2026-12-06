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

func TestPlayActionFieldRejectionParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	const prefix = "Internal Exception: io.netty.handler.codec.DecoderException: Failed to decode packet 'serverbound/minecraft:"
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range []struct {
				name, packet string
				id           int32
				body         []byte
			}{
				{"unknown_block_action", "player_action", server.IDPlayPlayerActionSB, append([]byte{8}, make([]byte, 10)...)},
				{"unknown_player_action", "player_command", server.IDPlayPlayerCommandSB, []byte{0, 8, 0}},
				{"unknown_tab_action", "seen_advancements", server.IDPlaySeenAdvancementsSB, []byte{2}},
				{"invalid_tab_identifier", "seen_advancements", server.IDPlaySeenAdvancementsSB, []byte{0, 1, 'X'}},
				{"unknown_recipe_book", "recipe_book_change_settings", server.IDPlayRecipeBookChangeSettingsSB, []byte{4, 0, 0}},
				{"too_many_book_pages", "edit_book", server.IDPlayEditBookSB, append([]byte{0, 101}, make([]byte, 102)...)},
				{"oversize_book_page", "edit_book", server.IDPlayEditBookSB, append(append([]byte{0, 1, 0x81, 0x08}, bytes.Repeat([]byte{'p'}, 1025)...), 0)},
				{"oversize_book_title", "edit_book", server.IDPlayEditBookSB, append([]byte{0, 0, 1, 33}, bytes.Repeat([]byte{'t'}, 33)...)},
				{"unknown_command_block_mode", "set_command_block", server.IDPlaySetCommandBlockSB, append(make([]byte, 9), 3, 0)},
				{"invalid_jigsaw_identifier", "set_jigsaw_block", server.IDPlaySetJigsawBlockSB, append(make([]byte, 8), 1, 'X', 1, 'b', 1, 'c', 0, 0, 0, 0)},
				{"oversize_sign_line", "sign_update", server.IDPlayUpdateSignSB, signFramingBody(193)},
				{"invalid_test_instance_identifier", "test_instance_block_action", server.IDPlayTestInstanceBlockActionSB, testInstanceFramingBody("X", []byte{8, 0, 1, 'x'})},
				{"invalid_test_instance_component", "test_instance_block_action", server.IDPlayTestInstanceBlockActionSB, testInstanceFramingBody("probe", []byte{3, 0, 0, 0, 0})},
				{"unknown_beacon_effect", "set_beacon", server.IDPlaySetBeaconSB, []byte{1, 127, 0}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					peer := openChatTestPeer(t, target.addr, "ActionFields")
					sendChatWirePacket(t, peer, tc.id, tc.body)
					assertPlayControlOutcome(t, peer, prefix+tc.packet+"'")
				})
			}
		})
	}
}

func TestAdvancementTabIdentifierWireParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	const selectTab = 0x55
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, "TabIdentifier")
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			for _, step := range []struct{ input, want string }{
				{"adventure/root", "minecraft:adventure/root"},
				{":story/root", "minecraft:story/root"},
			} {
				var request, want protocol.Buffer
				request.VarInt(0)
				request.String(step.input)
				want.Bool(true)
				want.String(step.want)
				sendChatWirePacket(t, peer, server.IDPlaySeenAdvancementsSB, request.Bytes())
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == selectTab || p.ID == server.IDPlayDisconnect
				})
				if err != nil || p.ID != selectTab || !bytes.Equal(p.Data, want.Bytes()) {
					t.Fatalf("tab %q yielded packet %#x, body %x, error %v, want body %x", step.input, p.ID, p.Data, err, want.Bytes())
				}
			}
		})
	}
}

func TestPlayerActionDirectionWireParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, "DigDirection")
			assertPlayControlOutcome(t, peer, "")
			var body, want protocol.Buffer
			body.VarInt(0)
			body.Position(0, 0, 0)
			body.Byte(0xff)
			body.VarInt(257)
			want.VarInt(257)
			sendChatWirePacket(t, peer, server.IDPlayPlayerActionSB, body.Bytes())
			ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
			defer cancel()
			p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == server.IDPlayBlockChangedAck || p.ID == server.IDPlayDisconnect
			})
			if err != nil || p.ID != server.IDPlayBlockChangedAck || !bytes.Equal(p.Data, want.Bytes()) {
				t.Fatalf("dig yielded packet %#x, body %x, error %v, want acknowledgement %x", p.ID, p.Data, err, want.Bytes())
			}
		})
	}
}
