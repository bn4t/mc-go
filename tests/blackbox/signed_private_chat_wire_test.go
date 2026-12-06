package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSignedPrivateMessageParity(t *testing.T) {
	targets, signer := requireChatCertificateService(t)
	for _, serverTarget := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(serverTarget.name, func(t *testing.T) {
			const senderName, recipientName = "PrivateSigner", "PrivateRecipient"
			sender := openSignedChatTestSender(t, serverTarget.addr, senderName, signer, [16]byte{6})
			recipient := openChatTestPeer(t, serverTarget.addr, recipientName)
			watcher := openChatTestPeer(t, serverTarget.addr, "PrivateWatcher")

			var argumentBytes protocol.Buffer
			argumentBytes.String("targets")
			argumentBytes.VarInt(6) // minecraft:entity
			argumentBytes.Byte(2)   // players only, multiple targets allowed
			advertised := false
			for _, p := range sender.peer.InitialPackets() {
				if p.ID == server.IDPlayCommands && bytes.Contains(p.Data, argumentBytes.Bytes()) {
					advertised = true
					break
				}
			}
			if !advertised {
				t.Fatal("Commands packet is missing the private message targets argument")
			}
			when := time.Now()
			send := func(index int32, root, target, text string) []byte {
				t.Helper()
				signature, checksum := sender.sign(t, index, when, text, nil)
				var b protocol.Buffer
				b.String(root + " " + target + " " + text)
				b.Long(when.UnixMilli())
				b.Long(testChatSalt)
				b.VarInt(1)
				b.String("message")
				b.Raw(signature)
				b.VarInt(0)
				b.Raw([]byte{0, 0, 0, checksum})
				sendChatWirePacket(t, sender.peer, server.IDPlayChatCommandSignedSB, b.Bytes())
				return signature
			}
			assertDelivery := func(peer *conformance.PlayClient, global, index, holder int32, text, target string, signature []byte) {
				t.Helper()
				var expected protocol.Buffer
				expected.VarInt(global)
				expected.UUID(sender.uuid)
				expected.VarInt(index)
				expected.Bool(true)
				expected.Raw(signature)
				expected.String(text)
				expected.Long(when.UnixMilli())
				expected.Long(testChatSalt)
				expected.VarInt(0)   // last-seen entries
				expected.Bool(false) // unsigned content
				expected.VarInt(0)   // filter
				expected.VarInt(holder)
				ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
				defer cancel()
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayPlayerChatCB })
				if err != nil {
					t.Fatalf("waiting for %s: %v", peer.Username(), err)
				}
				if !bytes.HasPrefix(p.Data, expected.Bytes()) {
					t.Fatalf("unexpected signed body for %s: %x", peer.Username(), p.Data)
				}
				r := bytes.NewReader(p.Data[expected.Len():])
				assertName := func(want string) {
					t.Helper()
					value, err := nbt.ReadUnnamed(r)
					name, _ := value.(map[string]any)
					if err != nil || name["text"] != want || name["insertion"] != want {
						t.Fatalf("%s display name = %#v, error %v, want %q", peer.Username(), value, err, want)
					}
				}
				assertName(senderName)
				hasTarget, err := protocol.ReadBool(r)
				if err != nil || hasTarget != (target != "") {
					t.Fatalf("target presence for %s = %t, error %v", peer.Username(), hasTarget, err)
				}
				if hasTarget {
					assertName(target)
				}
				if r.Len() != 0 {
					t.Fatalf("%d trailing chat bytes for %s", r.Len(), peer.Username())
				}
			}
			assertError := func(translation string) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
				defer cancel()
				p, err := sender.peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					if p.ID == server.IDPlayPlayerChatCB || p.ID == server.IDPlayDisconnect {
						return true
					}
					if p.ID != server.IDPlaySystemChatCB {
						return false
					}
					body, err := nbt.ReadUnnamed(bytes.NewReader(p.Data))
					return err == nil && containsCommandTranslation(body, translation)
				})
				if err != nil || p.ID != server.IDPlaySystemChatCB {
					t.Fatalf("want %s, got packet %#x, error %v", translation, p.ID, err)
				}
			}

			send(0, "msg", `"@a"`, "a quoted name stays literal")
			assertError("argument.entity.notfound.player")
			for i, command := range []struct{ root, target string }{
				{"msg", recipientName}, {"tell", "privaterecipient"}, {"w", `"PrivateRecipient"`},
			} {
				text := " private  text through " + command.root
				global := int32(i)
				index := global + 1 // the missing recipient consumed a signature link
				sig := send(index, command.root, command.target, text)
				assertDelivery(sender.peer, global, index, 4, text, recipientName, sig)
				assertDelivery(recipient, global, index, 3, text, "", sig)
			}
			send(4, "msg", "@a", "selector forbidden for this player")
			assertError("chat.disabled.invalid_command_signature")
			sender.send(t, 4, when, "after invalid selector", 0, 0, nil, false)
			assertError("chat.disabled.chain_broken")

			// Observe a command response on the watcher's still-open stream
			// after all private deliveries have reached both intended players.
			if err := watcher.Command("list"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
			defer cancel()
			p, err := watcher.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == server.IDPlayPlayerChatCB || (p.ID == server.IDPlaySystemChatCB && bytes.Contains(p.Data, []byte("commands.list.players")))
			})
			if err != nil || p.ID != server.IDPlaySystemChatCB {
				t.Fatalf("unaddressed watcher outcome = %#x, error %v", p.ID, err)
			}
		})
	}
}
