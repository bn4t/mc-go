package server

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"

	"mc-go/internal/protocol"
)

// TestOnlineModeLogin drives the whole encrypted login stage: the
// hello's shape (empty server id, X.509 key, 4-byte challenge,
// shouldAuthenticate), the key exchange, the AES/CFB8 stream, and a
// stubbed hasJoined whose profile UUID and properties land in Login
// Success. It then stays encrypted through Configuration and Play.
func TestOnlineModeLogin(t *testing.T) {
	t.Run("positive session hash", func(t *testing.T) { testOnlineModeLogin(t, false) })
	t.Run("negative session hash", func(t *testing.T) { testOnlineModeLogin(t, true) })
}

func testOnlineModeLogin(t *testing.T, negative bool) {
	t.Helper()
	profileID := "069a79f444e94726a5befca90e38aaf5"
	sessionIDs := make(chan string, 1)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("username") != "AuthPlayer" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		sessionIDs <- r.URL.Query().Get("serverId")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":   profileID,
			"name": "AuthPlayer",
			"properties": []map[string]string{
				{"name": "textures", "value": "dGV4dHVyZQ==", "signature": "c2ln"},
			},
		})
	}))
	defer stub.Close()

	s := New("unused")
	s.OnlineMode = true
	s.EnforceSecureProfile = false
	s.HasJoinedURL = stub.URL
	c, pr, pw := pipePair(t, s)
	defer c.Close()

	if err := sendHandshake(pw, ProtocolVersion, "localhost", 25565, NextLogin); err != nil {
		t.Fatal(err)
	}
	var b protocol.Buffer
	b.String("AuthPlayer")
	var zero [16]byte
	b.Raw(zero[:])
	if err := pw.WritePacket(IDLoginStart, b.Bytes()); err != nil {
		t.Fatal(err)
	}

	hello, err := pr.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	if hello.ID != IDLoginEncryptionReq {
		t.Fatalf("login resp id = %#x, want encryption_request 0x01", hello.ID)
	}
	hr := protocol.NewPacketReader(hello.Data)
	serverID, err := hr.String()
	if err != nil || serverID != "" {
		t.Fatalf("hello serverId = %q, err %v; want empty", serverID, err)
	}
	pubDER, err := hr.ByteArray()
	if err != nil || len(pubDER) == 0 {
		t.Fatalf("hello pubkey len = %d, err %v", len(pubDER), err)
	}
	pubAny, err := x509.ParsePKIXPublicKey(pubDER)
	if err != nil {
		t.Fatalf("hello pubkey not PKIX DER: %v", err)
	}
	pub, ok := pubAny.(*rsa.PublicKey)
	if !ok {
		t.Fatalf("hello pubkey type = %T, want RSA", pubAny)
	}
	if pub.N.BitLen() != 1024 {
		t.Fatalf("hello pubkey bits = %d, want 1024", pub.N.BitLen())
	}
	challenge, err := hr.ByteArray()
	if err != nil || len(challenge) != 4 {
		t.Fatalf("hello challenge len = %d, err %v; want 4", len(challenge), err)
	}
	shouldAuth, err := hr.Bool()
	if err != nil || !shouldAuth {
		t.Fatalf("hello shouldAuthenticate = %v, err %v; want true", shouldAuth, err)
	}
	if hr.Remaining() != 0 {
		t.Fatalf("hello has %d trailing bytes", hr.Remaining())
	}

	// The client proves the channel: RSA-encrypt the shared secret and
	// the challenge echo. Select a shared secret whose session hash has
	// the sign under test, using the public key actually sent on the wire.
	var secret [16]byte
	var digest [sha1.Size]byte
	for i := range 256 {
		secret[0] = byte(i)
		digest = sha1.Sum(append(secret[:], pubDER...))
		if (digest[0]&0x80 != 0) == negative {
			break
		}
	}
	if (digest[0]&0x80 != 0) != negative {
		t.Fatal("could not find a shared secret with the requested session hash sign")
	}
	want := new(big.Int)
	if negative {
		for i := range digest {
			digest[i] = ^digest[i]
		}
		want.SetBytes(digest[:]).Add(want, big.NewInt(1)).Neg(want)
	} else {
		want.SetBytes(digest[:])
	}
	secretEnc, err := rsa.EncryptPKCS1v15(rand.Reader, pub, secret[:])
	if err != nil {
		t.Fatal(err)
	}
	challengeEnc, err := rsa.EncryptPKCS1v15(rand.Reader, pub, challenge)
	if err != nil {
		t.Fatal(err)
	}
	var kb protocol.Buffer
	kb.VarInt(int32(len(secretEnc)))
	kb.Raw(secretEnc)
	kb.VarInt(int32(len(challengeEnc)))
	kb.Raw(challengeEnc)
	if err := pw.WritePacket(IDLoginKey, kb.Bytes()); err != nil {
		t.Fatal(err)
	}
	// Both sides switch to AES/CFB8 right after the key packet.
	cr, cw, err := protocol.CipherStreams(c, c, secret[:])
	if err != nil {
		t.Fatal(err)
	}
	pr = protocol.NewReader(cr)
	pw = protocol.NewWriter(cw)

	// Compression is negotiated inside the encrypted stream.
	setComp, err := pr.ReadPacket()
	if err != nil || setComp.ID != IDLoginSetCompression {
		t.Fatalf("want encrypted set compression 0x03, got %#x err %v", setComp.ID, err)
	}
	threshold, err := protocol.NewPacketReader(setComp.Data).VarInt()
	if err != nil || threshold != CompressionThreshold {
		t.Fatalf("threshold = %d, err %v", threshold, err)
	}
	pr.SetThreshold(threshold)
	pw.SetThreshold(threshold)

	success, err := pr.ReadPacket()
	if err != nil || success.ID != IDLoginSuccess {
		t.Fatalf("want encrypted login success 0x02, got %#x err %v", success.ID, err)
	}
	sr := protocol.NewPacketReader(success.Data)
	uuid, err := sr.UUID()
	if err != nil {
		t.Fatal(err)
	}
	var wantUUID [16]byte
	for i := 0; i < 16; i++ {
		var v uint64
		if _, err := fmt.Sscanf(profileID[i*2:i*2+2], "%02x", &v); err != nil {
			t.Fatal(err)
		}
		wantUUID[i] = byte(v)
	}
	if uuid != wantUUID {
		t.Fatalf("success uuid = %x, want profile %x", uuid, wantUUID)
	}
	name, err := sr.String()
	if err != nil || name != "AuthPlayer" {
		t.Fatalf("success name = %q, err %v", name, err)
	}
	propCount, err := sr.VarInt()
	if err != nil || propCount != 1 {
		t.Fatalf("property count = %d, err %v; want 1", propCount, err)
	}
	pname, _ := sr.String()
	pval, _ := sr.String()
	hasSig, _ := sr.Bool()
	psig, _ := sr.String()
	if pname != "textures" || pval != "dGV4dHVyZQ==" || !hasSig || psig != "c2ln" {
		t.Fatalf("property = {%q %q sig=%q}, want textures/dGV4dHVyZQ==/c2ln", pname, pval, psig)
	}
	select {
	case got := <-sessionIDs:
		if expected := want.Text(16); got != expected {
			t.Fatalf("hasJoined serverId = %q, want %q", got, expected)
		}
	default:
		t.Fatal("no hasJoined request received")
	}

	if err := pw.WritePacket(IDLoginAcknowledged, nil); err != nil {
		t.Fatal(err)
	}
	var packs protocol.Buffer
	writeKnownPacks(&packs, knownPacksSelection)
	if err := pw.WritePacket(IDConfigKnownPacks, packs.Bytes()); err != nil {
		t.Fatal(err)
	}
	if packet := waitForEncryptedPacket(t, pr, IDConfigFinish); len(packet.Data) != 0 {
		t.Fatalf("encrypted Finish Configuration body has %d bytes", len(packet.Data))
	}
	if err := pw.WritePacket(IDConfigFinishAck, nil); err != nil {
		t.Fatal(err)
	}
	join, err := pr.ReadPacket()
	if err != nil || join.ID != IDPlayJoinGame {
		t.Fatalf("want encrypted Play Login, got %#x, %v", join.ID, err)
	}
	// The final two 776 fields are Online Mode and Enforce Secure Chat.
	if len(join.Data) < 2 || join.Data[len(join.Data)-2] != 1 {
		t.Fatal("Play Login did not advertise the encrypted session as online mode")
	}
	if err := pw.WritePacket(IDPlayPlayerLoadedSB, nil); err != nil {
		t.Fatal(err)
	}
	var list protocol.Buffer
	list.String("list")
	if err := pw.WritePacket(IDPlayChatCommandSB, list.Bytes()); err != nil {
		t.Fatal(err)
	}
	message := waitForEncryptedPacket(t, pr, IDPlaySystemChatCB)
	if !bytes.Contains(message.Data, []byte("commands.list.players")) ||
		!bytes.Contains(message.Data, []byte("AuthPlayer")) {
		t.Fatalf("encrypted command reply missing the player list: %x", message.Data)
	}
}

func waitForEncryptedPacket(t *testing.T, reader *protocol.Reader, id int32) protocol.Packet {
	t.Helper()
	for {
		packet, err := reader.ReadPacket()
		if err != nil {
			t.Fatalf("waiting for encrypted packet %#x: %v", id, err)
		}
		if packet.ID == id {
			return packet
		}
	}
}

// TestOnlineModeBadChallenge pins the "Protocol error" disconnect a
// client gets when the challenge echo doesn't decrypt back to the
// hello's token.
func TestOnlineModeBadChallenge(t *testing.T) {
	s := New("unused")
	s.OnlineMode = true
	c, pr, pw := pipePair(t, s)
	defer c.Close()

	if err := sendHandshake(pw, ProtocolVersion, "localhost", 25565, NextLogin); err != nil {
		t.Fatal(err)
	}
	var b protocol.Buffer
	b.String("AuthPlayer")
	var zero [16]byte
	b.Raw(zero[:])
	if err := pw.WritePacket(IDLoginStart, b.Bytes()); err != nil {
		t.Fatal(err)
	}
	hello, err := pr.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	hr := protocol.NewPacketReader(hello.Data)
	_, _ = hr.String()
	pubDER, err := hr.ByteArray()
	if err != nil {
		t.Fatal(err)
	}
	pubAny2, err := x509.ParsePKIXPublicKey(pubDER)
	if err != nil {
		t.Fatal(err)
	}
	pub, ok := pubAny2.(*rsa.PublicKey)
	if !ok {
		t.Fatalf("pubkey type = %T, want RSA", pubAny2)
	}
	// Wrong shared secret AND wrong challenge echo — vanilla throws
	// IllegalStateException("Protocol error") and drops the session.
	secretEnc, err := rsa.EncryptPKCS1v15(rand.Reader, pub, make([]byte, 16))
	if err != nil {
		t.Fatal(err)
	}
	challengeEnc, err := rsa.EncryptPKCS1v15(rand.Reader, pub, []byte{9, 9, 9, 9})
	if err != nil {
		t.Fatal(err)
	}
	var kb protocol.Buffer
	kb.VarInt(int32(len(secretEnc)))
	kb.Raw(secretEnc)
	kb.VarInt(int32(len(challengeEnc)))
	kb.Raw(challengeEnc)
	if err := pw.WritePacket(IDLoginKey, kb.Bytes()); err != nil {
		t.Fatal(err)
	}
	disconnect, err := pr.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	if disconnect.ID != IDLoginDisconnect {
		t.Fatalf("want login disconnect 0x00, got %#x", disconnect.ID)
	}
}
