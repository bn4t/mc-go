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
	return unsignedChatBodyWithAck(text, 0, [3]byte{}, 0)
}

func unsignedChatBodyWithAck(text string, offset int32, bits [3]byte, checksum byte) []byte {
	var body protocol.Buffer
	body.String(text)
	body.Long(time.Now().UnixMilli())
	body.Long(0)
	body.Bool(false)
	body.VarInt(offset)
	body.Raw(bits[:])
	body.Byte(checksum)
	return body.Bytes()
}

func TestChatAcknowledgementParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	const failed = "multiplayer.disconnect.chat_validation_failed"
	const after = "chat acknowledgement check"
	const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
	const packet = "serverbound/minecraft:chat_ack"
	const malformed = decoder + "Failed to decode packet '" + packet + "'"
	const trailing = decoder + "java.io.IOException: Packet play/" + packet + " (ServerboundChatAckPacket) was larger than I expected, found "
	const suffix = " bytes extra whilst reading packet " + packet
	negative := protocol.AppendVarInt(nil, -1)
	cases := []struct {
		name, reason string
		id           int32
		body         []byte
		detail       string
	}{
		{"standalone_zero", "", server.IDPlayChatAckSB, []byte{0}, ""},
		{"standalone_noncanonical_zero", "", server.IDPlayChatAckSB, []byte{0x80, 0}, ""},
		{"standalone_zero_with_high_fifth_byte", "", server.IDPlayChatAckSB, []byte{0x80, 0x80, 0x80, 0x80, 0x10}, ""},
		{"standalone_positive", failed, server.IDPlayChatAckSB, []byte{1}, ""},
		{"standalone_negative", failed, server.IDPlayChatAckSB, negative, ""},
		{"standalone_empty", "", server.IDPlayChatAckSB, nil, malformed},
		{"standalone_truncated", "", server.IDPlayChatAckSB, []byte{0x80}, malformed},
		{"standalone_six_byte_varint", "", server.IDPlayChatAckSB, []byte{0x80, 0x80, 0x80, 0x80, 0x80, 0}, malformed},
		{"standalone_trailing", "", server.IDPlayChatAckSB, []byte{0, 0}, trailing + "1" + suffix},
		{"standalone_two_trailing", "", server.IDPlayChatAckSB, []byte{0x80, 0, 0, 0}, trailing + "2" + suffix},
		{"standalone_negative_trailing", "", server.IDPlayChatAckSB, append(negative, 0), trailing + "1" + suffix},
		{"checksum_empty", "", server.IDPlayChatMessageSB, unsignedChatBodyWithAck(after, 0, [3]byte{}, 1), ""},
		{"checksum_wrong", failed, server.IDPlayChatMessageSB, unsignedChatBodyWithAck(after, 0, [3]byte{}, 2), ""},
		{"offset_positive", failed, server.IDPlayChatMessageSB, unsignedChatBodyWithAck(after, 1, [3]byte{}, 0), ""},
		{"offset_negative", failed, server.IDPlayChatMessageSB, unsignedChatBodyWithAck(after, -1, [3]byte{}, 0), ""},
		{"missing_signature", failed, server.IDPlayChatMessageSB, unsignedChatBodyWithAck(after, 0, [3]byte{1}, 0), ""},
		{"bit_outside_window", failed, server.IDPlayChatMessageSB, unsignedChatBodyWithAck(after, 0, [3]byte{0, 0, 0x10}, 0), ""},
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
						Username: "AckWire" + strconv.Itoa(i), Timeout: 15 * time.Second,
					})
					if err != nil {
						t.Fatal(err)
					}
					defer peer.Close()
					ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
					defer cancel()
					const initial = "unsigned message before acknowledgement"
					sendChatWirePacket(t, peer, server.IDPlayChatMessageSB, unsignedChatBody(initial))
					assertUnsignedChatIndex(t, waitForChatAckProbe(t, ctx, peer, initial, ""), 0)

					sendChatWirePacket(t, peer, tc.id, tc.body)
					if tc.detail != "" {
						assertPlayControlOutcome(t, peer, tc.detail)
						return
					}
					if tc.id == server.IDPlayChatAckSB && tc.reason == "" {
						sendChatWirePacket(t, peer, server.IDPlayChatMessageSB, unsignedChatBody(after))
					}
					response := waitForChatAckProbe(t, ctx, peer, after, tc.reason)
					if tc.reason == "" {
						assertUnsignedChatIndex(t, response, 1)
					}
				})
			}
		})
	}
}

func assertUnsignedChatIndex(t *testing.T, p conformance.Packet, want int32) {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	if index, err := r.VarInt(); err != nil || index != want {
		t.Fatalf("recipient message index = %d, want %d, error %v", index, want, err)
	}
	if _, err := r.UUID(); err != nil {
		t.Fatal(err)
	}
	if index, err := r.VarInt(); err != nil || index != 0 {
		t.Fatalf("unsigned sender message index = %d, want 0, error %v", index, err)
	}
}

func sendChatWirePacket(t *testing.T, peer *conformance.PlayClient, id int32, body []byte) {
	t.Helper()
	if err := peer.SendPacket(id, body); err != nil {
		t.Fatal(err)
	}
}

func waitForChatAckProbe(t *testing.T, ctx context.Context, peer *conformance.PlayClient, text, reason string) conformance.Packet {
	t.Helper()
	p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		return p.ID == server.IDPlayDisconnect || p.ID == server.IDPlayPlayerChatCB
	})
	if err != nil {
		t.Fatalf("waiting for chat outcome: %v", err)
	}
	if reason == "" {
		if p.ID != server.IDPlayPlayerChatCB || !bytes.Contains(p.Data, []byte(text)) {
			t.Fatalf("expected relayed chat text, got packet %#x (%q)", p.ID, p.Data)
		}
		return p
	}
	assertChatDisconnect(t, ctx, peer, p, reason)
	return p
}

func assertChatDisconnect(t *testing.T, ctx context.Context, peer *conformance.PlayClient, packet conformance.Packet, want string) {
	t.Helper()
	if packet.ID != server.IDPlayDisconnect {
		t.Fatalf("expected Play Disconnect, got ID %#x", packet.ID)
	}
	payload := bytes.NewReader(packet.Data)
	root, err := nbt.ReadUnnamed(payload)
	reason, _ := root.(map[string]any)
	if err != nil || payload.Len() != 0 || reason["translate"] != want {
		t.Fatalf("expected %s, got %#v, %v", want, root, err)
	}
	if p, err := peer.ReadPacket(ctx); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("want close after Play Disconnect, got packet %#x, %v", p.ID, err)
	}
}

func TestChatMessageWireParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	maxText := strings.Repeat("é", 256)
	supplementary := strings.Repeat("🟪", 129)
	const message = "chat wire probe"
	body := unsignedChatBody(message)
	const textEnd = 1 + len(message)
	const saltEnd = textEnd + 16
	signedPrefix := append(bytes.Clone(body[:saltEnd]), 1)
	const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
	const packet = "serverbound/minecraft:chat"
	const malformed = decoder + "Failed to decode packet '" + packet + "'"
	const trailing = decoder + "java.io.IOException: Packet play/" + packet + " (ServerboundChatPacket) was larger than I expected, found "
	const suffix = " bytes extra whilst reading packet " + packet
	cases := []struct {
		name   string
		body   []byte
		text   string
		reason string
		detail string
	}{
		{"unicode_limit", unsignedChatBody(maxText), maxText, "", ""},
		{"empty_body", nil, "", "", malformed},
		{"truncated_text_length", []byte{0x80}, "", "", malformed},
		{"truncated_text", []byte{8, 'A'}, "", "", malformed},
		{"beyond_utf16_limit", unsignedChatBody(supplementary), "", "", malformed},
		{"beyond_byte_limit", unsignedChatBody(strings.Repeat("界", 257)), "", "", malformed},
		{"missing_timestamp", body[:textEnd], "", "", malformed},
		{"missing_salt", body[:textEnd+8], "", "", malformed},
		{"missing_signature_flag", body[:saltEnd], "", "", malformed},
		{"truncated_signature", append(signedPrefix, bytes.Repeat([]byte{5}, 255)...), "", "", malformed},
		{"truncated_checksum", body[:len(body)-1], "", "", malformed},
		{"trailing", append(bytes.Clone(body), 0), "", "", trailing + "1" + suffix},
		{"two_trailing", append(bytes.Clone(body), 0, 0), "", "", trailing + "2" + suffix},
		{"illegal_with_trailing", append(unsignedChatBody("line\nbreak"), 0), "", "", trailing + "1" + suffix},
		{"malformed_utf8_invalid_byte", unsignedChatBody("a\xffb"), "a�b", "", ""},
		{"malformed_utf8_surrogate", unsignedChatBody("a\xed\xa0\x80b"), "a�b", "", ""},
		{"illegal_character", unsignedChatBody("line\nbreak"), "", "multiplayer.disconnect.illegal_characters", ""},
		{"formatting_character", unsignedChatBody("§7test"), "", "multiplayer.disconnect.illegal_characters", ""},
		{"literal_slash", unsignedChatBody("/wire_probe"), "/wire_probe", "", ""},
		{"empty", unsignedChatBody(""), "", "", ""},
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
					if tc.detail != "" {
						assertPlayDecodeDetail(t, ctx, peer, response, tc.detail)
						return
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
					assertChatDisconnect(t, ctx, peer, response, tc.reason)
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
