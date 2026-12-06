package blackbox

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestCommandSuggestionWireParity(t *testing.T) {
	const name = "SuggestWire"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.SetOpLevel(name, 4)
	})
	defer targets.cleanup()
	request := func(tx int32, text string) []byte {
		var b protocol.Buffer
		b.VarInt(tx)
		b.VarInt(int32(len(text)))
		b.Raw([]byte(text))
		return b.Bytes()
	}
	selectorBody := func(tx, start int32) []byte {
		var b protocol.Buffer
		b.VarInt(tx)
		b.VarInt(start)
		b.Raw([]byte{1, 6}) // replacement length and suggestion count
		for _, tip := range []struct{ text, key string }{
			{"@a", "allPlayers"}, {"@e", "allEntities"}, {"@n", "nearestEntity"},
			{"@p", "nearestPlayer"}, {"@r", "randomPlayer"}, {"@s", "self"},
		} {
			b.String(tip.text)
			b.Raw([]byte{1, 10, 8, 0, 9})
			b.Raw([]byte("translate"))
			key := "argument.entity.selector." + tip.key
			b.UShort(uint16(len(key)))
			b.Raw([]byte(key))
			b.Byte(0)
		}
		return b.Bytes()
	}
	const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
	const packet = "serverbound/minecraft:command_suggestion"
	const failed = decoder + "Failed to decode packet '" + packet + "'"
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			maxText := "/f" + strings.Repeat("😀", 16249)
			for _, sample := range []struct {
				name, text string
				tx         int32
				body       []byte
			}{
				{"literal", "/liST", -4, []byte{0xfc, 0xff, 0xff, 0xff, 0x0f, 1, 4, 1, 4, 'l', 'i', 's', 't', 0}},
				{"empty", "/list xyz", 17, []byte{17, 0, 0, 0}},
				{"unit_suffix", "/time add 2", 18, []byte{18, 11, 0, 3, 1, 'd', 0, 1, 's', 0, 1, 't', 0}},
				{"message_selector", "/msg @", -1, selectorBody(-1, 5)},
				{"teleport_selector", "/tp @", 0, selectorBody(0, 4)},
				{"max_utf16", maxText, 99, []byte{99, 0, 0, 0}},
			} {
				t.Run(sample.name, func(t *testing.T) {
					sendChatWirePacket(t, peer, server.IDPlayCommandSuggestionSB, request(sample.tx, sample.text))
					ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
					defer cancel()
					p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
						return p.ID == server.IDPlayCommandSuggestionsCB
					})
					if err != nil || !bytes.Equal(p.Data, sample.body) {
						t.Fatalf("suggestions %x, want %x: %v", p.Data, sample.body, err)
					}
				})
			}
			for _, malformed := range []struct {
				name   string
				body   []byte
				detail string
			}{
				{"truncated", []byte{7, 0x80}, failed},
				{"too_long", request(7, maxText+"x"), failed},
				{"trailing", append(request(7, "/li"), 0), decoder +
					"java.io.IOException: Packet play/" + packet +
					" (ServerboundCommandSuggestionPacket) was larger than I expected, found 1 bytes extra whilst reading packet " + packet},
			} {
				t.Run(malformed.name, func(t *testing.T) {
					bad := openChatTestPeer(t, target.addr, "SuggestBad")
					sendChatWirePacket(t, bad, server.IDPlayCommandSuggestionSB, malformed.body)
					assertPlayControlOutcome(t, bad, malformed.detail)
				})
			}
		})
	}
}
