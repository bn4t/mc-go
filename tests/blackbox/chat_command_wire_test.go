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

func TestUnsignedChatCommandWireParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()

	commandBody := func(command string) []byte {
		return append(protocol.AppendVarInt(nil, int32(len(command))), command...)
	}
	cases := []struct {
		name       string
		payload    []byte
		disconnect string
		reply      string
	}{
		{"list", commandBody("list"), "", "commands.list.players"},
		{"unicode_at_limit", commandBody(strings.Repeat("é", 32767)), "", "command.unknown.command"},
		{"supplementary_over_limit", commandBody(strings.Repeat("🟪", 16384)), "disconnect.genericReason", ""},
		{"truncated", []byte{4, 'l', 'i', 's'}, "disconnect.genericReason", ""},
		{"trailing", append(commandBody("list"), 0), "disconnect.genericReason", ""},
		{"illegal_character", commandBody("list\n"), "multiplayer.disconnect.illegal_characters", ""},
		{"illegal_path_tab", commandBody("data get block 8 -59 8 Items[\t"), "multiplayer.disconnect.illegal_characters", ""},
	}
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for i, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					peer, err := conformance.OpenPlay(t.Context(), conformance.Config{
						Endpoint: target.addr, Protocol: server.ProtocolVersion,
						Username: "CommandWire" + strconv.Itoa(i), Timeout: 15 * time.Second,
					})
					if err != nil {
						t.Fatal(err)
					}
					defer peer.Close()
					sendChatWirePacket(t, peer, server.IDPlayChatCommandSB, tc.payload)
					ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
					defer cancel()
					p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
						return p.ID == server.IDPlayDisconnect || (p.ID == server.IDPlaySystemChatCB &&
							(bytes.Contains(p.Data, []byte("commands.list.players")) ||
								bytes.Contains(p.Data, []byte("command.unknown.command"))))
					})
					if err != nil {
						t.Fatalf("waiting for command outcome: %v", err)
					}
					if tc.disconnect != "" {
						assertChatDisconnect(t, ctx, peer, p, tc.disconnect)
						return
					}
					if p.ID != server.IDPlaySystemChatCB {
						t.Fatalf("expected command reply, got packet %#x", p.ID)
					}
					r := bytes.NewReader(p.Data)
					value, err := nbt.ReadUnnamed(r)
					overlay, overlayErr := protocol.ReadBool(r)
					if err != nil || overlayErr != nil || overlay || r.Len() != 0 || !containsCommandTranslation(value, tc.reply) {
						t.Fatalf("expected %q, got %#v, error %v", tc.reply, value, err)
					}
				})
			}
		})
	}
}

func containsCommandTranslation(value any, key string) bool {
	component, _ := value.(map[string]any)
	if component["translate"] == key {
		return true
	}
	extras, _ := component["extra"].(nbt.List)
	for _, child := range extras.Items {
		if containsCommandTranslation(child, key) {
			return true
		}
	}
	return false
}
