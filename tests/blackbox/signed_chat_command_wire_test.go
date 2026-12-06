package blackbox

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSignedChatCommandWireParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()

	var prefix protocol.Buffer
	prefix.String("list")
	prefix.Long(time.Now().UnixMilli())
	prefix.Long(0)
	withTail := func(tail []byte) []byte {
		return append(append([]byte(nil), prefix.Bytes()...), tail...)
	}
	withArgument := func(name string, signatureSize int, acknowledgement []byte) []byte {
		var tail protocol.Buffer
		tail.VarInt(1)
		tail.String(name)
		tail.Raw(make([]byte, signatureSize))
		tail.Raw(acknowledgement)
		return withTail(tail.Bytes())
	}
	parseFailure := "disconnect.genericReason"
	chatFailure := "multiplayer.disconnect.chat_validation_failed"
	cases := []struct {
		name, disconnect string
		payload          []byte
	}{
		{"empty_signatures", "", withTail([]byte{0, 0, 0, 0, 0, 1})},
		{"too_many_signatures", parseFailure, withTail([]byte{9})},
		{"negative_signatures", parseFailure, withTail(protocol.AppendVarInt(nil, -1))},
		{"long_argument_name", parseFailure, withArgument(strings.Repeat("é", 17), 256, []byte{0, 0, 0, 0, 0})},
		{"short_signature", parseFailure, withArgument("message", 255, nil)},
		{"truncated_acknowledgement", parseFailure, withTail([]byte{0, 0, 0, 0, 0})},
		{"trailing_byte", parseFailure, withTail([]byte{0, 0, 0, 0, 0, 0, 0})},
		{"impossible_acknowledgement", chatFailure, withTail([]byte{0, 1, 0, 0, 0, 0})},
	}
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for i, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					peer, err := conformance.OpenPlay(t.Context(), conformance.Config{
						Endpoint: target.addr, Protocol: server.ProtocolVersion,
						Username: "SignedWire" + strconv.Itoa(i), Timeout: 15 * time.Second,
					})
					if err != nil {
						t.Fatal(err)
					}
					defer peer.Close()
					sendChatWirePacket(t, peer, server.IDPlayChatCommandSignedSB, tc.payload)
					ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
					defer cancel()
					p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
						return p.ID == server.IDPlayDisconnect || (p.ID == server.IDPlaySystemChatCB &&
							bytes.Contains(p.Data, []byte("commands.list.players")))
					})
					if err != nil {
						t.Fatalf("waiting for signed command outcome: %v", err)
					}
					if tc.disconnect != "" {
						assertChatDisconnect(t, ctx, peer, p, tc.disconnect)
						return
					}
					if p.ID != server.IDPlaySystemChatCB {
						t.Fatalf("expected /list reply, got packet %#x", p.ID)
					}
					r := bytes.NewReader(p.Data)
					value, err := nbt.ReadUnnamed(r)
					overlay, overlayErr := protocol.ReadBool(r)
					if err != nil || overlayErr != nil || overlay || r.Len() != 0 ||
						!containsCommandTranslation(value, "commands.list.players") {
						t.Fatalf("expected /list reply, got %#v, error %v", value, err)
					}
				})
			}
		})
	}
}
