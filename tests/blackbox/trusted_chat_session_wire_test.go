package blackbox

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func generateChatTestKey(t *testing.T) (*rsa.PrivateKey, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return key, der
}

func requireChatCertificateService(t *testing.T, operators ...string) (targets, *rsa.PrivateKey) {
	t.Helper()
	signer, rootDER := generateChatTestKey(t)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/publickeys" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"profilePropertyKeys":   []any{},
			"playerCertificateKeys": []any{map[string]any{"publicKey": rootDER}},
		})
	}))
	t.Cleanup(service.Close)
	t.Setenv("JAVA_TOOL_OPTIONS", "-Dminecraft.api.session.host="+service.URL+
		" -Dminecraft.api.services.host="+service.URL+" -Dminecraft.api.profiles.host="+service.URL)
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(operators...)}, func(s *server.Server) {
		s.ProfileKeySetURL = service.URL + "/publickeys"
		s.OpsRequired = true
		for _, name := range operators {
			s.SetOpLevel(name, 4)
		}
	})
	t.Cleanup(targets.cleanup)
	return targets, signer
}

func certifyChatTestKey(t *testing.T, signer *rsa.PrivateKey, playerDER []byte, session, uuid [16]byte, expires int64) []byte {
	t.Helper()
	var signed protocol.Buffer
	signed.UUID(uuid)
	signed.Long(expires)
	signed.Raw(playerDER)
	digest := sha1.Sum(signed.Bytes())
	signature, err := rsa.SignPKCS1v15(rand.Reader, signer, crypto.SHA1, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	var body protocol.Buffer
	body.UUID(session)
	body.Long(expires)
	body.VarInt(int32(len(playerDER)))
	body.Raw(playerDER)
	body.VarInt(int32(len(signature)))
	body.Raw(signature)
	return body.Bytes()
}

func openChatTestPeer(t *testing.T, addr, name string) *conformance.PlayClient {
	t.Helper()
	peer, err := conformance.OpenPlay(t.Context(), conformance.Config{
		Endpoint: addr, Protocol: server.ProtocolVersion, Username: name, Timeout: 15 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	return peer
}

func TestTrustedChatSessionParity(t *testing.T) {
	targets, signer := requireChatCertificateService(t)
	_, playerDER := generateChatTestKey(t)
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			const senderName = "ProfileProbe"
			sender := openChatTestPeer(t, target.addr, senderName)
			watcher := openChatTestPeer(t, target.addr, "ProfileWatcher")
			expires := time.Now().Add(time.Hour).UnixMilli()
			senderID := server.OfflineUUID(senderName)
			signed := certifyChatTestKey(t, signer, playerDER, [16]byte{2}, senderID, expires)
			sendChatWirePacket(t, sender, server.IDPlayChatSessionUpdateSB, signed)
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			var expected protocol.Buffer
			expected.Byte(0x02) // Initialize Chat
			expected.VarInt(1)
			expected.UUID(senderID)
			expected.Bool(true)
			expected.Raw(signed)
			for _, peer := range []*conformance.PlayClient{sender, watcher} {
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == server.IDPlayPlayerInfoUpdate && len(p.Data) > 0 && p.Data[0] == 0x02
				})
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(p.Data, expected.Bytes()) {
					t.Fatalf("Initialize Chat = %x", p.Data)
				}
			}
			late := openChatTestPeer(t, target.addr, "LateProfileWatch")
			if !slices.ContainsFunc(late.InitialPackets(), func(p conformance.Packet) bool {
				return p.ID == server.IDPlayPlayerInfoUpdate && bytes.Contains(p.Data, signed)
			}) {
				t.Fatal("late joiner missed the verified chat session")
			}
			wrong := openChatTestPeer(t, target.addr, "WrongProfile")
			rejectCtx, cancelReject := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancelReject()
			sendChatWirePacket(t, wrong, server.IDPlayChatSessionUpdateSB, signed)
			reply, err := wrong.WaitPacket(rejectCtx, func(p conformance.Packet) bool { return p.ID == server.IDPlayDisconnect })
			if err != nil {
				t.Fatal(err)
			}
			assertChatDisconnect(t, rejectCtx, wrong, reply, "multiplayer.disconnect.invalid_public_key_signature")
			older := certifyChatTestKey(t, signer, playerDER, [16]byte{3}, senderID, expires-1000)
			sendChatWirePacket(t, sender, server.IDPlayChatSessionUpdateSB, older)
			reply, err = sender.WaitPacket(rejectCtx, func(p conformance.Packet) bool { return p.ID == server.IDPlayDisconnect })
			if err != nil {
				t.Fatal(err)
			}
			assertChatDisconnect(t, rejectCtx, sender, reply, "multiplayer.disconnect.expired_public_key")
		})
	}
}
