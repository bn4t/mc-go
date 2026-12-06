package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"reflect"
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

func TestSignedEmoteRelayParity(t *testing.T) {
	targets, signer := requireChatCertificateService(t)
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			const username = "SignedEmote"
			sender := openSignedChatTestSender(t, target.addr, username, signer, [16]byte{4})
			watcher := openChatTestPeer(t, target.addr, "EmoteWatcher")
			var actionNode protocol.Buffer
			actionNode.Byte(0x06) // executable argument, no suggested completions
			actionNode.VarInt(0)
			actionNode.String("action")
			actionNode.VarInt(20) // minecraft:message in the 776 registry
			advertised := false
			for _, p := range sender.peer.InitialPackets() {
				if p.ID == server.IDPlayCommands && bytes.Contains(p.Data, actionNode.Bytes()) {
					advertised = true
					break
				}
			}
			if !advertised {
				t.Fatal("Commands packet did not advertise the executable action message argument")
			}
			when := time.Now()
			sendEmote := func(index int32, argument, action string) []byte {
				t.Helper()
				var body protocol.Buffer
				body.String("me " + action)
				body.Long(when.UnixMilli())
				body.Long(testChatSalt)
				var signature []byte
				if argument == "" {
					body.VarInt(0)
				} else {
					signature, _ = sender.sign(t, index, when, action, nil)
					body.VarInt(1)
					body.String(argument)
					body.Raw(signature)
				}
				body.VarInt(0)
				body.Raw([]byte{0, 0, 0, 1})
				sendChatWirePacket(t, sender.peer, server.IDPlayChatCommandSignedSB, body.Bytes())
				return signature
			}
			assertSystem := func(reason string) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
				defer cancel()
				if _, err := sender.peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					if p.ID != server.IDPlaySystemChatCB {
						return false
					}
					value, err := nbt.ReadUnnamed(bytes.NewReader(p.Data))
					body, _ := value.(map[string]any)
					return err == nil && body["translate"] == reason && body["color"] == "red"
				}); err != nil {
					t.Fatalf("want %s: %v", reason, err)
				}
			}
			assertRelay := func(index, holder int32, action string, signature []byte) {
				t.Helper()
				var prefix protocol.Buffer
				prefix.VarInt(index) // recipient global index
				prefix.UUID(sender.uuid)
				prefix.VarInt(index) // sender signature index
				prefix.Bool(true)
				prefix.Raw(signature)
				prefix.String(action)
				prefix.Long(when.UnixMilli())
				prefix.Long(testChatSalt)
				prefix.VarInt(0)   // no last-seen entries
				prefix.Bool(false) // no unsigned content
				prefix.VarInt(0)   // pass-through filter
				prefix.VarInt(holder)
				uuid := make([]int32, 4)
				for i := range uuid {
					uuid[i] = int32(binary.BigEndian.Uint32(sender.uuid[4*i:]))
				}
				name := map[string]any{
					"text": username, "insertion": username,
					"click_event": map[string]any{"action": "suggest_command", "command": "/tell " + username + " "},
					"hover_event": map[string]any{"action": "show_entity", "id": "minecraft:player", "name": username, "uuid": uuid},
				}
				ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
				defer cancel()
				for _, peer := range []*conformance.PlayClient{sender.peer, watcher} {
					p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayPlayerChatCB })
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.HasPrefix(p.Data, prefix.Bytes()) {
						t.Fatalf("unexpected Player Chat body for %s: %x", peer.Username(), p.Data)
					}
					tail := bytes.NewReader(p.Data[prefix.Len():])
					gotName, nameErr := nbt.ReadUnnamed(tail)
					hasTarget, targetErr := protocol.ReadBool(tail)
					if nameErr != nil || !reflect.DeepEqual(gotName, name) || targetErr != nil || hasTarget || tail.Len() != 0 {
						t.Fatalf("unexpected chat decoration for %s: name=%#v (%v), target=%v (%v), remaining=%d", peer.Username(), gotName, nameErr, hasTarget, targetErr, tail.Len())
					}
				}
			}
			sendEmote(0, "", "missing signature")
			assertSystem("chat.disabled.missingProfileKey")
			const action = " leading  and repeated spaces"
			assertRelay(0, 2, action, sendEmote(0, "action", action))
			const followup = "signed chat after emote"
			assertRelay(1, 1, followup, sender.send(t, 1, when, followup, 0, 0, nil, false))
			sendEmote(2, "message", "wrong argument name")
			assertSystem("chat.disabled.invalid_command_signature")
			sender.send(t, 2, when, "after wrong argument", 0, 0, nil, false)
			assertSystem("chat.disabled.chain_broken")
		})
	}
}
