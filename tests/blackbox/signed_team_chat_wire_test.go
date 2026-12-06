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

func TestSignedTeamMessageAndAnnouncementParity(t *testing.T) {
	const operator = "Announcement"
	targets, signer := requireChatCertificateService(t, operator)
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			actor := openSignedChatTestSender(t, target.addr, operator, signer, [16]byte{8})
			teammate := openChatTestPeer(t, target.addr, "TeamFriend")
			outsider := openSignedChatTestSender(t, target.addr, "Outsider", signer, [16]byte{9})
			checkAdvertisement := func(peer *conformance.PlayClient, wantSay bool) {
				t.Helper()
				for _, p := range peer.InitialPackets() {
					if p.ID != server.IDPlayCommands {
						continue
					}
					if bytes.Contains(p.Data, []byte("\x03say")) != wantSay ||
						!bytes.Contains(p.Data, []byte("\x07teammsg")) || !bytes.Contains(p.Data, []byte("\x02tm")) {
						t.Fatalf("unexpected signed command advertisement for %s", peer.Username())
					}
					return
				}
				t.Fatalf("missing Commands packet for %s", peer.Username())
			}
			checkAdvertisement(actor.peer, true)
			checkAdvertisement(outsider.peer, false)
			for _, cmd := range []struct{ text, translation string }{
				{"team add blue", "commands.team.add.success"},
				{"team join blue Announcement", "commands.team.join.success.single"},
				{"team join blue TeamFriend", "commands.team.join.success.single"},
			} {
				if err := actor.peer.Command(cmd.text); err != nil {
					t.Fatal(err)
				}
				assertSignedCommandFeedback(t, actor.peer, cmd.translation)
			}
			when := time.Now()
			send := func(sender signedChatTestSender, index int32, root, text string) []byte {
				t.Helper()
				sig, checksum := sender.sign(t, index, when, text, nil)
				var b protocol.Buffer
				b.String(root + " " + text)
				b.Long(when.UnixMilli())
				b.Long(testChatSalt)
				b.VarInt(1)
				b.String("message")
				b.Raw(sig)
				b.VarInt(0)
				b.Raw([]byte{0, 0, 0, checksum})
				sendChatWirePacket(t, sender.peer, server.IDPlayChatCommandSignedSB, b.Bytes())
				return sig
			}
			assertDelivery := func(peer *conformance.PlayClient, sender signedChatTestSender, global, index, holder int32, text string, sig []byte) {
				t.Helper()
				var prefix protocol.Buffer
				prefix.VarInt(global)
				prefix.UUID(sender.uuid)
				prefix.VarInt(index)
				prefix.Bool(true)
				prefix.Raw(sig)
				prefix.String(text)
				prefix.Long(when.UnixMilli())
				prefix.Long(testChatSalt)
				prefix.VarInt(0)   // last-seen entries
				prefix.Bool(false) // unsigned content
				prefix.VarInt(0)   // filter
				prefix.VarInt(holder)
				ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
				defer cancel()
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayPlayerChatCB })
				if err != nil {
					t.Fatalf("waiting for %s to receive %q: %v", peer.Username(), text, err)
				}
				if !bytes.HasPrefix(p.Data, prefix.Bytes()) {
					t.Fatalf("unexpected signed packet for %s: %x", peer.Username(), p.Data)
				}
				r := bytes.NewReader(p.Data[prefix.Len():])
				value, err := nbt.ReadUnnamed(r)
				name, _ := value.(map[string]any)
				if err != nil || name["insertion"] != sender.peer.Username() {
					t.Fatalf("unexpected sender name %#v, error %v", value, err)
				}
				hasTarget, err := protocol.ReadBool(r)
				if err != nil || hasTarget != (holder == 6 || holder == 7) {
					t.Fatalf("target presence for holder %d = %t, error %v", holder, hasTarget, err)
				}
				if hasTarget {
					v, err := nbt.ReadUnnamed(r)
					target, _ := v.(map[string]any)
					click, _ := target["click_event"].(map[string]any)
					hover, _ := target["hover_event"].(map[string]any)
					if err != nil || target["translate"] != "chat.square_brackets" || click["command"] != "/teammsg " ||
						!containsCommandTranslation(hover["value"], "chat.type.team.hover") ||
						!bytes.Contains(p.Data[prefix.Len():], []byte("blue")) {
						t.Fatalf("unexpected team target %#v, error %v", v, err)
					}
				}
				if r.Len() != 0 {
					t.Fatalf("%d trailing chat bytes for %s", r.Len(), peer.Username())
				}
			}
			for i, root := range []string{"tm", "teammsg"} {
				index := int32(i)
				text := " team  words through " + root
				sig := send(actor, index, root, text)
				assertDelivery(actor.peer, actor, index, index, 7, text, sig)
				assertDelivery(teammate, actor, index, index, 6, text, sig)
			}
			const announce = "all  players"
			sig := send(actor, 2, "say", announce)
			assertDelivery(actor.peer, actor, 2, 2, 5, announce, sig)
			assertDelivery(teammate, actor, 2, 2, 5, announce, sig)
			assertDelivery(outsider.peer, actor, 0, 2, 5, announce, sig)

			send(outsider, 0, "tm", "no team")
			assertSignedCommandFeedback(t, outsider.peer, "commands.teammsg.failed.noteam")
			const followup = "after missing team"
			sig = outsider.send(t, 1, when, followup, 0, 0, nil, false)
			assertDelivery(outsider.peer, outsider, 1, 1, 1, followup, sig)
			send(outsider, 2, "say", "unauthorized")
			assertSignedCommandFeedback(t, outsider.peer, "chat.disabled.invalid_command_signature")
			outsider.send(t, 2, when, "after forbidden announcement", 0, 0, nil, false)
			assertSignedCommandFeedback(t, outsider.peer, "chat.disabled.chain_broken")
		})
	}
}

func assertSignedCommandFeedback(t *testing.T, peer *conformance.PlayClient, translation string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	defer cancel()
	p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		if p.ID == server.IDPlayPlayerChatCB || p.ID == server.IDPlayDisconnect {
			return true
		}
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		value, err := nbt.ReadUnnamed(bytes.NewReader(p.Data))
		return err == nil && containsCommandTranslation(value, translation)
	})
	if err != nil || p.ID != server.IDPlaySystemChatCB {
		t.Fatalf("want %s, got packet %#x, error %v", translation, p.ID, err)
	}
}
