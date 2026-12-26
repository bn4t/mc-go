//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Identifier rejects the exact namespace "..". Single dots, longer dot
// sequences and the same characters in an unqualified path are legal.
// Keep this separate from validation of names used for template files.
func TestIdentifierNamespaceParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			serial := 0
			for _, x := range []struct {
				packet         string
				id             int32
				prefix, suffix []byte
			}{
				{"set_jigsaw_block", server.IDPlaySetJigsawBlockSB, make([]byte, 8), make([]byte, 6)},
				{"set_jigsaw_block", server.IDPlaySetJigsawBlockSB, make([]byte, 9), make([]byte, 5)},
				{"set_jigsaw_block", server.IDPlaySetJigsawBlockSB, make([]byte, 10), make([]byte, 4)},
				{"test_instance_block_action", server.IDPlayTestInstanceBlockActionSB, append(make([]byte, 9), 1), make([]byte, 7)},
				{"custom_payload", server.IDPlayCustomPayloadSB, nil, nil},
				{"seen_advancements", server.IDPlaySeenAdvancementsSB, []byte{0}, nil},
				{"set_game_rule", server.IDPlaySetGameRuleSB, []byte{1}, []byte{0}},
				{"custom_click_action", server.IDPlayCustomClickActionSB, nil, []byte{1, 0}},
				{"cookie_response", server.IDPlayCookieResponseSB, nil, []byte{0}},
			} {
				for _, name := range []string{"..:entry", ".:entry", "...:entry", "..", "sample:.."} {
					// A valid unsolicited cookie has a separate terminal response.
					if x.id == server.IDPlayCookieResponseSB && name != "..:entry" {
						continue
					}
					serial++
					t.Run(fmt.Sprintf("%s-%d-%s", x.packet, len(x.prefix), name), func(t *testing.T) {
						peer := openChatTestPeer(t, host.addr, fmt.Sprintf("Namespace%d", serial))
						var b protocol.Buffer
						b.Raw(x.prefix)
						editorString(&b, name)
						b.Raw(x.suffix)
						sendChatWirePacket(t, peer, x.id, b.Bytes())
						if name == "..:entry" {
							assertPlayControlOutcome(t, peer, "Internal Exception: io.netty.handler.codec.DecoderException: Failed to decode packet 'serverbound/minecraft:"+x.packet+"'")
						} else {
							editorReceipt(t, peer, nil)
						}
					})
				}
			}
		})
	}
}
