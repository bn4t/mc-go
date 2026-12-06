package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"reflect"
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

func assertUnsignedPlayerChat(t *testing.T, body []byte, sender, text string) {
	t.Helper()
	packet := bytes.NewReader(body)
	wantUUID := server.OfflineUUID(sender)
	global, err := protocol.ReadVarInt(packet)
	if err != nil || global != 0 {
		t.Fatalf("first client message index = %d, error %v", global, err)
	}
	if uuid, err := protocol.ReadUUID(packet); err != nil || uuid != wantUUID {
		t.Fatalf("sender UUID = %x, want %x, error %v", uuid, wantUUID, err)
	}
	if index, err := protocol.ReadVarInt(packet); err != nil || index != 0 {
		t.Fatalf("first sender message index = %d, error %v", index, err)
	}
	if signature, err := protocol.ReadBool(packet); err != nil || signature {
		t.Fatalf("signature present = %t, error %v", signature, err)
	}
	if content, err := protocol.ReadString(packet); err != nil || content != text {
		t.Fatalf("message text = %q, want %q, error %v", content, text, err)
	}
	if stamp, err := protocol.ReadLong(packet); err != nil || stamp <= 0 {
		t.Fatalf("message timestamp = %d, error %v", stamp, err)
	}
	if salt, err := protocol.ReadLong(packet); err != nil || salt != 0 {
		t.Fatalf("unsigned salt = %d, error %v", salt, err)
	}
	if previous, err := protocol.ReadVarInt(packet); err != nil || previous != 0 {
		t.Fatalf("previous message count = %d, error %v", previous, err)
	}
	if unsigned, err := protocol.ReadBool(packet); err != nil || unsigned {
		t.Fatalf("unsigned text override present = %t, error %v", unsigned, err)
	}
	if filter, err := protocol.ReadVarInt(packet); err != nil || filter != 0 {
		t.Fatalf("filter type = %d, error %v", filter, err)
	}
	if chatType, err := protocol.ReadVarInt(packet); err != nil || chatType != 1 {
		t.Fatalf("chat type holder = %d, want minecraft:chat (1), error %v", chatType, err)
	}
	name, err := nbt.ReadUnnamed(packet)
	if err != nil {
		t.Fatal(err)
	}
	wantName := map[string]any{
		"text":      sender,
		"insertion": sender,
		"click_event": map[string]any{
			"action":  "suggest_command",
			"command": "/tell " + sender + " ",
		},
		"hover_event": map[string]any{
			"action": "show_entity",
			"id":     "minecraft:player",
			"name":   sender,
			"uuid": []int32{
				int32(binary.BigEndian.Uint32(wantUUID[0:4])),
				int32(binary.BigEndian.Uint32(wantUUID[4:8])),
				int32(binary.BigEndian.Uint32(wantUUID[8:12])),
				int32(binary.BigEndian.Uint32(wantUUID[12:16])),
			},
		},
	}
	if !reflect.DeepEqual(name, wantName) {
		t.Fatalf("sender component = %#v, want %#v", name, wantName)
	}
	if target, err := protocol.ReadBool(packet); err != nil || target || packet.Len() != 0 {
		t.Fatalf("target name present = %t with %d trailing bytes, error %v", target, packet.Len(), err)
	}
}
