package blackbox

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func unsignedChatBody(text string) []byte {
	var body protocol.Buffer
	body.String(text)
	body.Long(time.Now().UnixMilli())
	body.Long(0)
	body.Bool(false)
	body.VarInt(0)
	body.Raw([]byte{0, 0, 0})
	body.Byte(0)
	return body.Bytes()
}

func TestChatMessageWireParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	maxText := strings.Repeat("é", 256)
	supplementary := strings.Repeat("🟪", 129)
	body := unsignedChatBody("chat wire probe")
	cases := []struct {
		name   string
		body   []byte
		text   string
		reason string
	}{
		{"unicode_limit", unsignedChatBody(maxText), maxText, ""},
		{"beyond_utf16_limit", unsignedChatBody(supplementary), "", "disconnect.genericReason"},
		{"truncated", body[:len(body)-1], "", "disconnect.genericReason"},
		{"trailing", append(append([]byte(nil), body...), 0), "", "disconnect.genericReason"},
		{"illegal_character", unsignedChatBody("line\nbreak"), "", "multiplayer.disconnect.illegal_characters"},
		{"formatting_character", unsignedChatBody("§7test"), "", "multiplayer.disconnect.illegal_characters"},
		{"literal_slash", unsignedChatBody("/wire_probe"), "/wire_probe", ""},
		{"empty", unsignedChatBody(""), "", ""},
	}
	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			for i, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					peer, err := conformance.OpenPlay(t.Context(), conformance.Config{
						Endpoint: target.address, Protocol: server.ProtocolVersion,
						Username: "ChatWire" + strconv.Itoa(i), Timeout: 15 * time.Second,
					})
					if err != nil {
						t.Fatal(err)
					}
					defer peer.Close()
					if err := peer.SendPacket(server.IDPlayChatMessageSB, tc.body); err != nil {
						t.Fatal(err)
					}
					ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
					defer cancel()
					response, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
						return p.ID == server.IDPlayDisconnect || p.ID == server.IDPlayPlayerChatCB
					})
					if err != nil {
						t.Fatalf("waiting for chat response: %v", err)
					}
					if tc.reason == "" {
						if response.ID != server.IDPlayPlayerChatCB {
							t.Fatalf("expected Player Chat, got ID %#x", response.ID)
						}
						reader := protocol.NewPacketReader(response.Data)
						if _, err := reader.VarInt(); err != nil {
							t.Fatal(err)
						}
						if _, err := reader.UUID(); err != nil {
							t.Fatal(err)
						}
						if _, err := reader.VarInt(); err != nil {
							t.Fatal(err)
						}
						if signature, err := reader.Bool(); err != nil || signature {
							t.Fatalf("expected absent signature, got %t, %v", signature, err)
						}
						if text, err := reader.String(); err != nil || text != tc.text {
							t.Fatalf("Player Chat message = %q, want %q, error %v", text, tc.text, err)
						}
						return
					}
					if response.ID != server.IDPlayDisconnect {
						t.Fatalf("expected Play Disconnect, got ID %#x", response.ID)
					}
					if tc.reason == "disconnect.genericReason" {
						assertPlayDecodeDisconnect(t, ctx, peer, response)
						return
					}
					payload := bytes.NewReader(response.Data)
					root, err := nbt.ReadUnnamed(payload)
					reason, _ := root.(map[string]any)
					if err != nil || payload.Len() != 0 || reason["translate"] != tc.reason {
						t.Fatalf("expected %s, got %#v, %v", tc.reason, root, err)
					}
					if packet, err := peer.ReadPacket(ctx); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
						t.Fatalf("want close after Play Disconnect, got packet %#x, %v", packet.ID, err)
					}
				})
			}
		})
	}
}
