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
				{"unknown_player_action", "player_command", server.IDPlayPlayerCommandSB, []byte{0, 8, 0}},
				{"unknown_tab_action", "seen_advancements", server.IDPlaySeenAdvancementsSB, []byte{2}},
				{"invalid_tab_identifier", "seen_advancements", server.IDPlaySeenAdvancementsSB, []byte{0, 1, 'X'}},
				{"unknown_recipe_book", "recipe_book_change_settings", server.IDPlayRecipeBookChangeSettingsSB, []byte{4, 0, 0}},
				{"too_many_book_pages", "edit_book", server.IDPlayEditBookSB, append([]byte{0, 101}, make([]byte, 102)...)},
				{"oversize_book_page", "edit_book", server.IDPlayEditBookSB, append(append([]byte{0, 1, 0x81, 0x08}, bytes.Repeat([]byte{'p'}, 1025)...), 0)},
				{"oversize_book_title", "edit_book", server.IDPlayEditBookSB, append([]byte{0, 0, 1, 33}, bytes.Repeat([]byte{'t'}, 33)...)},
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
