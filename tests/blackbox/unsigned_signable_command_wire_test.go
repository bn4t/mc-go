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

func TestUnsignedSignableCommandEnvelopeParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	const disguisedChat = 0x21
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			const username = "OfflineCommand"
			peer := openChatTestPeer(t, target.addr, username)
			await := func(text string) conformance.Packet {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
				defer cancel()
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == server.IDPlayDisconnect ||
						((p.ID == server.IDPlayPlayerChatCB || p.ID == disguisedChat) && bytes.Contains(p.Data, []byte(text)))
				})
				if err != nil {
					t.Fatalf("waiting for %q: %v", text, err)
				}
				return p
			}
			for i, text := range []string{"no profile signature", "untrusted  signature bytes"} {
				var command protocol.Buffer
				command.String("me " + text)
				command.Long(123)
				command.Long(456)
				command.VarInt(int32(i))
				if i == 1 {
					command.String("action")
					command.Raw(make([]byte, 256))
				}
				command.VarInt(0)
				command.Raw([]byte{0, 0, 0, 1})
				before := time.Now().Add(-time.Second).UnixMilli()
				sendChatWirePacket(t, peer, server.IDPlayChatCommandSignedSB, command.Bytes())
				p := await(text)
				if p.ID != server.IDPlayPlayerChatCB {
					t.Fatalf("signed envelope produced packet %#x, want Player Chat", p.ID)
				}
				r := protocol.NewPacketReader(p.Data)
				global, _ := r.VarInt()
				sender, _ := r.UUID()
				link, _ := r.VarInt()
				signed, _ := r.Bool()
				body, _ := r.String()
				stamp, _ := r.Long()
				salt, _ := r.Long()
				seen, _ := r.VarInt()
				override, _ := r.Bool()
				filter, _ := r.VarInt()
				holder, err := r.VarInt()
				if global != int32(i) || sender != server.OfflineUUID(username) || link != 0 || signed || body != text ||
					stamp < before || stamp > time.Now().Add(time.Second).UnixMilli() || salt != 0 || seen != 0 || override || filter != 0 || holder != 2 || err != nil {
					t.Fatalf("unexpected unsigned Player Chat body %x", p.Data)
				}
			}
			const plain = "ordinary command packet"
			if err := peer.Command("me " + plain); err != nil {
				t.Fatal(err)
			}
			if p := await(plain); p.ID != disguisedChat {
				t.Fatalf("ordinary command produced packet %#x, want Disguised Chat", p.ID)
			}
		})
	}
}

func TestNestedCommandSignatureBoundaryParity(t *testing.T) {
	const username = "NestedSigner"
	targets, signer := requireChatCertificateService(t, username)
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			sender := openSignedChatTestSender(t, target.addr, username, signer, [16]byte{10})
			actor := openChatTestPeer(t, target.addr, "NestedActor")
			when := time.Now()
			send := func(command string, signature []byte) {
				t.Helper()
				var b protocol.Buffer
				b.String(command)
				b.Long(when.UnixMilli())
				b.Long(testChatSalt)
				if signature == nil {
					b.VarInt(0)
				} else {
					b.VarInt(1)
					b.String("action")
					b.Raw(signature)
				}
				b.VarInt(0)
				b.Raw([]byte{0, 0, 0, 1})
				sendChatWirePacket(t, sender.peer, server.IDPlayChatCommandSignedSB, b.Bytes())
			}
			const text = "nested emote"
			send("execute as NestedActor run me "+text, nil)
			for _, peer := range []*conformance.PlayClient{sender.peer, actor} {
				ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == 0x21 && bytes.Contains(p.Data, []byte(text)) })
				cancel()
				if err != nil || !bytes.Contains(p.Data, []byte("NestedActor")) {
					t.Fatalf("nested emote for %s: %x, error %v", peer.Username(), p.Data, err)
				}
			}
			sig := sender.send(t, 0, when, "after unsigned nested command", 0, 0, nil, false)
			ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
			_, err := sender.peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == server.IDPlayPlayerChatCB && bytes.Contains(p.Data, sig)
			})
			cancel()
			if err != nil {
				t.Fatalf("unsigned nested command should leave the first signature link available: %v", err)
			}
			forged, _ := sender.sign(t, 1, when, "nested with signature", nil)
			send("execute run me nested with signature", forged)
			assertSignedCommandFeedback(t, sender.peer, "chat.disabled.invalid_command_signature")
			sender.send(t, 1, when, "after invalid nested signature", 0, 0, nil, false)
			assertSignedCommandFeedback(t, sender.peer, "chat.disabled.chain_broken")
		})
	}
}
