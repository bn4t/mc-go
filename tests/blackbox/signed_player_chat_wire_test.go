package blackbox

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type signedChatTestSender struct {
	peer    *conformance.PlayClient
	key     *rsa.PrivateKey
	uuid    [16]byte
	session [16]byte
}

const testChatSalt = int64(45)

func (sender signedChatTestSender) sign(t *testing.T, index int32, when time.Time, text string, seen [][]byte) ([]byte, byte) {
	t.Helper()
	var content protocol.Buffer
	content.Int(1)
	content.UUID(sender.uuid)
	content.UUID(sender.session)
	content.Int(index)
	content.Long(testChatSalt)
	content.Long(when.Unix())
	content.Int(int32(len(text)))
	content.Raw([]byte(text))
	content.Int(int32(len(seen)))
	checksum := int32(1)
	for _, sig := range seen {
		content.Raw(sig)
		hash := int32(1)
		for _, b := range sig {
			hash = 31*hash + int32(int8(b))
		}
		checksum = 31*checksum + hash
	}
	digest := sha256.Sum256(content.Bytes())
	signature, err := rsa.SignPKCS1v15(rand.Reader, sender.key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	if byte(checksum) == 0 {
		checksum = 1
	}
	return signature, byte(checksum)
}

func (sender signedChatTestSender) send(t *testing.T, index int32, when time.Time, text string, offset int32, bits byte, seen [][]byte, tamper bool) []byte {
	t.Helper()
	signature, checksum := sender.sign(t, index, when, text, seen)
	if tamper {
		signature[0] ^= 1
	}
	var body protocol.Buffer
	body.String(text)
	body.Long(when.UnixMilli())
	body.Long(testChatSalt)
	body.Bool(true)
	body.Raw(signature)
	body.VarInt(offset)
	body.Raw([]byte{0, 0, bits, checksum})
	sendChatWirePacket(t, sender.peer, server.IDPlayChatMessageSB, body.Bytes())
	return signature
}

func openSignedChatTestSender(t *testing.T, addr, name string, signer *rsa.PrivateKey, session [16]byte) signedChatTestSender {
	t.Helper()
	key, der := generateChatTestKey(t)
	peer := openChatTestPeer(t, addr, name)
	uuid := server.OfflineUUID(name)
	certificate := certifyChatTestKey(t, signer, der, session, uuid, time.Now().Add(time.Hour).UnixMilli())
	sendChatWirePacket(t, peer, server.IDPlayChatSessionUpdateSB, certificate)
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	defer cancel()
	if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		return p.ID == server.IDPlayPlayerInfoUpdate && bytes.Contains(p.Data, certificate)
	}); err != nil {
		t.Fatal(err)
	}
	return signedChatTestSender{peer: peer, key: key, uuid: uuid, session: session}
}

func TestSignedPlayerChatRelayParity(t *testing.T) {
	targets, signer := requireChatCertificateService(t)
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			alice := openSignedChatTestSender(t, target.addr, "SignedAlice", signer, [16]byte{1})
			bob := openSignedChatTestSender(t, target.addr, "SignedBob", signer, [16]byte{2})
			assertRelay := func(global, index int32, sender signedChatTestSender, text string, when time.Time, sig []byte, references ...int32) {
				t.Helper()
				var expected protocol.Buffer
				expected.VarInt(global)
				expected.UUID(sender.uuid)
				expected.VarInt(index)
				expected.Bool(true)
				expected.Raw(sig)
				expected.String(text)
				expected.Long(when.UnixMilli())
				expected.Long(testChatSalt)
				expected.VarInt(int32(len(references)))
				for _, ref := range references {
					expected.VarInt(ref)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
				defer cancel()
				for _, peer := range []*conformance.PlayClient{alice.peer, bob.peer} {
					p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayPlayerChatCB })
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.HasPrefix(p.Data, expected.Bytes()) {
						t.Fatalf("unexpected Player Chat body for %s: %x", peer.Username(), p.Data)
					}
				}
			}
			when := time.Now()
			first := alice.send(t, 0, when, "first signed message", 0, 0, nil, false)
			assertRelay(0, 0, alice, "first signed message", when, first)
			second := bob.send(t, 0, when, "signed reply", 1, 0x08, [][]byte{first}, false)
			assertRelay(1, 0, bob, "signed reply", when, second, 1)

			var offset protocol.Buffer
			offset.VarInt(2)
			sendChatWirePacket(t, alice.peer, server.IDPlayChatAckSB, offset.Bytes())
			third := alice.send(t, 1, when, "signed follow-up", 0, 0x0c, [][]byte{first, second}, false)
			assertRelay(2, 1, alice, "signed follow-up", when, third, 2, 1)

			assertSystem := func(reason string) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
				defer cancel()
				if _, err := alice.peer.WaitPacket(ctx, func(p conformance.Packet) bool {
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
			seen := [][]byte{first, second, third}
			alice.send(t, 2, when, "invalid signature", 1, 0x0e, seen, true)
			assertSystem("chat.disabled.invalid_signature")
			alice.send(t, 2, when, "after broken chain", 0, 0x0e, seen, false)
			assertSystem("chat.disabled.chain_broken")
		})
	}
}
