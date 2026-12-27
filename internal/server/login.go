package server

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"mc-go/internal/event"
	"mc-go/internal/plugin"
	"mc-go/internal/protocol"
)

const notWhitelistedTranslation = "multiplayer.disconnect.not_whitelisted"

// handleLogin authenticates the client and negotiates framing before
// advancing the session into Configuration.
func (s *Server) handleLogin(sess *Session) {
	p, err := sess.pr.ReadPacket()
	if err != nil || s.rejectInvalidLoginPacket(sess, p, IDLoginStart) || p.ID != IDLoginStart {
		return
	}
	r := protocol.NewPacketReader(p.Data)
	strict := sess.clientProto.Load() == ProtocolVersion
	name, err := readLoginStartBody(r, strict)
	if err != nil {
		if strict {
			s.sendLoginPacketDecodeError(sess, "hello", "ServerboundHelloPacket", 0)
		}
		return
	}
	if !strict && (name == "" || len(name) > 16) {
		return
	}
	if extra := r.Remaining(); extra != 0 {
		if strict {
			s.sendLoginPacketDecodeError(sess, "hello", "ServerboundHelloPacket", extra)
		} else {
			s.sendLoginDisconnect(sess, fmt.Sprintf(
				`{"translate":"disconnect.genericReason","with":["Login Start has %d trailing byte(s)"]}`, extra))
		}
		return
	}
	if strict && strings.ContainsFunc(name, func(ch rune) bool { return ch <= ' ' || ch >= 127 }) {
		s.sendLoginProtocolError(sess, "java.lang.IllegalStateException: Invalid characters in username")
		return
	}
	ver := sess.ver
	sess.profile, _ = s.javaProfileFor(ver.Protocol)
	const serverFullLogin = `{"translate":"` + serverFullTranslation + `"}`
	offlineWhitelist := s.usesOfflineUUIDAdmission(ver.Protocol) && s.whitelistOn.Load()
	if !offlineWhitelist && s.loginCapacityRejects(name, ver.Protocol) {
		s.sendLoginDisconnect(sess, serverFullLogin)
		return
	}

	// Online mode runs the vanilla encryption handshake first: the
	// hello packet (empty server id, X.509 key, 4-byte challenge,
	// shouldAuthenticate), the key response proving the client owns
	// the channel, the AES/CFB8 stream, then the session-server
	// lookup whose verified profile replaces the offline identity.
	if s.OnlineMode {
		uuid, props, ok := s.loginEncrypted(sess, name)
		if !ok {
			return
		}
		sess.setIdentity(name, uuid)
		sess.profileProps = props
	} else {
		sess.setIdentity(name, offlineUUID(name))
	}
	beforeWhitelist, afterWhitelist := s.loginBanReasons(sess, offlineWhitelist)
	if beforeWhitelist != "" {
		s.sendLoginDisconnect(sess, beforeWhitelist)
		return
	}
	if !s.whitelistAllows(&sess.playerRecord, false) {
		s.sendLoginDisconnect(sess,
			`{"translate":"`+notWhitelistedTranslation+`"}`)
		return
	}
	if afterWhitelist != "" {
		s.sendLoginDisconnect(sess, afterWhitelist)
		return
	}
	if offlineWhitelist && s.loginCapacityRejects(name, ver.Protocol) {
		s.sendLoginDisconnect(sess, serverFullLogin)
		return
	}
	if ver.Protocol == ProtocolVersion {
		if request := s.loginCookie.Load(); request != nil && !s.requestLoginCookie(sess, name, request) {
			return
		}
		if queries := s.loginQueries.Load(); queries != nil && !s.runLoginCustomQueries(sess, name, *queries) {
			return
		}
	}
	if s.secureProfilesConfigured(ver.Protocol) {
		s.profileCertificateKeys()
	}
	var reservationErr error
	s.simulationAction(func() { reservationErr = s.reservePlayerOwned(s.runtimeCtx, &sess.playerRecord) })
	if reservationErr != nil {
		if errors.Is(reservationErr, errPlayerCapacity) {
			s.sendLoginDisconnect(sess, serverFullLogin)
			return
		}
		message := reservationErr.Error()
		var callbackErr *plugin.CallbackError
		if errors.As(reservationErr, &callbackErr) {
			log.Printf("admission policy failed: %v", reservationErr)
			message = "Admission policy failed"
		}
		reason, _ := json.Marshal(map[string]string{"text": message})
		s.sendLoginDisconnect(sess, string(reason))
		return
	}
	if s.bus != nil {
		s.bus.Publish(event.TopicPlayerLogin, map[string]string{"name": name})
	}
	log.Printf("%s logged in from %s", name, sess.conn.RemoteAddr())

	profile, ok := s.javaProfileFor(sess.ver.Protocol)
	if !ok || profile.admissionError() != nil {
		return
	}
	if !s.requestLoginJavaCookie(sess) {
		return
	}

	if threshold := s.NetworkCompressionThreshold; threshold >= 0 {
		// Set Compression uses the original framing. The queued writer
		// switch applies to the next outbound packet, and the reader
		// applies the new framing to Login Acknowledged.
		var sc protocol.Buffer
		sc.VarInt(threshold)
		if err := sess.write(sess.ids().LoginSetCompression, sc.Bytes()); err != nil {
			return
		}
		sess.setWriteThreshold(threshold)
		sess.pr.SetServerboundThreshold(threshold)
	}

	login := javaLoginSuccess{UUID: sess.uuid, Name: name}
	if s.OnlineMode {
		login.Properties = sess.profileProps
	}
	// The 776 codec requires a session UUID after profile properties.
	_, _ = rand.Read(login.SessionID[:])
	login.SessionID[6] = (login.SessionID[6] & 0x0f) | 0x40
	login.SessionID[8] = (login.SessionID[8] & 0x3f) | 0x80
	if err := sess.write(sess.ids().LoginSuccess, profile.encodeLoginSuccess(login)); err != nil {
		return
	}

	ack, err := sess.pr.ReadPacket()
	if err != nil || ack.ID != IDLoginAcknowledged || len(ack.Data) != 0 {
		return
	}
	// Login has accepted the last frame that can switch input streams.
	// Configuration and Play keep one reader, even during reconfiguration.
	sess.pr.EnableReadAhead()
	sess.configBroadcastMu.Lock()
	sess.configBroadcastOpen = true
	sess.state.Store(StateConfiguration)
	sess.configBroadcastMu.Unlock()
	s.handleConfig(sess)
}

func (s *Server) loginCapacityRejects(name string, protocol int32) bool {
	return s.javaAdmissionCount(protocol) >= s.MaxPlayers && !s.canCheckLoginLimitException(name)
}

func (s *Server) canCheckLoginLimitException(name string) bool {
	if s.OnlineMode {
		return s.hasPlayerLimitException(nil)
	}
	uuid := offlineUUID(name)
	return s.hasPlayerLimitException(&uuid)
}

func readLoginStartBody(r *protocol.PacketReader, strict bool) (string, error) {
	var name string
	var err error
	if strict {
		name, err = readJavaString(r, 16)
	} else {
		name, err = r.String()
	}
	if err != nil {
		return "", err
	}
	_, err = r.UUID()
	return name, err
}

func readLoginKeyBody(r *protocol.PacketReader) (secret, challenge []byte, err error) {
	secret, err = r.ByteArray()
	if err != nil {
		return nil, nil, err
	}
	challenge, err = r.ByteArray()
	return secret, challenge, err
}

func (s *Server) rejectInvalidLoginPacket(sess *Session, packet protocol.Packet, expected int32) bool {
	if sess.clientProto.Load() != ProtocolVersion {
		return false
	}
	if s.rejectLoginCookieResponse(sess, packet) {
		return true
	}
	if _, registered := officialName(PacketStateLogin, PacketDirServerbound, packet.ID); !registered {
		s.sendLoginDisconnect(sess, fmt.Sprintf(
			`{"translate":"disconnect.genericReason","with":["Unregistered Login packet ID %#x"]}`, packet.ID))
		return true
	}
	if packet.ID == expected {
		return false
	}
	r := protocol.NewPacketReader(packet.Data)
	var name, packetType, detail string
	var err error
	switch packet.ID {
	case IDLoginStart:
		name, packetType, detail = "hello", "ServerboundHelloPacket", "Unexpected hello packet"
		_, err = readLoginStartBody(r, true)
	case IDLoginKey:
		name, packetType, detail = "key", "ServerboundKeyPacket", "Unexpected key packet"
		_, _, err = readLoginKeyBody(r)
	case IDLoginAcknowledged:
		name, packetType, detail = "login_acknowledged", "ServerboundLoginAcknowledgedPacket", "Unexpected login acknowledgement packet"
	case IDLoginCustomQueryAnswer:
		_, err = readLoginCustomQueryTransaction(r)
		if err != nil {
			s.sendLoginPacketDecodeError(sess, "custom_query_answer", "ServerboundCustomQueryAnswerPacket", 0)
		} else {
			s.sendLoginDisconnect(sess, `{"translate":"multiplayer.disconnect.unexpected_query_response"}`)
		}
		return true
	default:
		return false
	}
	if err != nil {
		s.sendLoginPacketDecodeError(sess, name, packetType, 0)
	} else if extra := r.Remaining(); extra != 0 {
		s.sendLoginPacketDecodeError(sess, name, packetType, extra)
	} else {
		s.sendLoginProtocolError(sess, "java.lang.IllegalStateException: "+detail)
	}
	return true
}

func (s *Server) sendLoginDisconnect(sess *Session, reason string) {
	var b protocol.Buffer
	b.String(reason)
	_ = sess.write(sess.ids().LoginDisconnect, b.Bytes())
	sess.flush(2 * time.Second)
}

func (s *Server) sendLoginProtocolError(sess *Session, detail string) {
	reason, _ := json.Marshal(struct {
		Translate string   `json:"translate"`
		With      []string `json:"with"`
	}{Translate: "disconnect.genericReason", With: []string{"Internal Exception: " + detail}})
	s.sendLoginDisconnect(sess, string(reason))
}

func (s *Server) sendLoginPacketDecodeError(sess *Session, name, packetType string, extra int) {
	s.sendLoginProtocolError(sess, javaPacketDecodeDetail(PacketStateLogin, name, packetType, extra))
}

// profileProperty is one GameProfile properties entry — the Mojang
// texture blob is the live user.
type profileProperty struct {
	name, value string
	signature   *string
}

const mojangHasJoined = "https://sessionserver.mojang.com/session/minecraft/hasJoined"

var (
	loginKeyMu   sync.Mutex
	loginKeyPair *rsa.PrivateKey
	loginKeyDER  []byte
)

// loginKey lazily generates the server's RSA keypair the way vanilla's
// MinecraftServer.getKeyPair does — 1024-bit, X.509-encoded public key.
func (s *Server) loginKey() (*rsa.PrivateKey, []byte, error) {
	loginKeyMu.Lock()
	defer loginKeyMu.Unlock()
	if loginKeyPair == nil {
		k, err := rsa.GenerateKey(rand.Reader, 1024)
		if err != nil {
			return nil, nil, err
		}
		loginKeyPair = k
		// PublicKey.getEncoded() is the X.509 SubjectPublicKeyInfo
		// (PKIX) encoding, not raw PKCS#1 — the differential hello
		// test caught a DER-format mismatch here.
		loginKeyDER, _ = x509.MarshalPKIXPublicKey(&k.PublicKey)
	}
	return loginKeyPair, loginKeyDER, nil
}

// loginEncrypted runs the online-mode handshake after Login Start:
// encryption_request hello, the ServerboundKey response's challenge
// check, the AES/CFB8 stream arm, and the hasJoined profile lookup.
// Returns the verified profile's UUID + properties; the session is
// already disconnected on false.
func (s *Server) loginEncrypted(sess *Session, name string) ([16]byte, []profileProperty, bool) {
	priv, pubDER, err := s.loginKey()
	if err != nil {
		return [16]byte{}, nil, false
	}
	// The challenge is Ints.toByteArray(random.nextInt()) — four
	// big-endian bytes the client echoes back RSA-encrypted.
	var challenge [4]byte
	_, _ = rand.Read(challenge[:])

	var hello protocol.Buffer
	hello.String("")
	hello.VarInt(int32(len(pubDER)))
	hello.Raw(pubDER)
	hello.VarInt(int32(len(challenge)))
	hello.Raw(challenge[:])
	hello.Bool(true) // shouldAuthenticate
	if err := sess.write(IDLoginEncryptionReq, hello.Bytes()); err != nil {
		return [16]byte{}, nil, false
	}

	p, err := sess.pr.ReadPacket()
	if err != nil || s.rejectInvalidLoginPacket(sess, p, IDLoginKey) || p.ID != IDLoginKey {
		return [16]byte{}, nil, false
	}
	r := protocol.NewPacketReader(p.Data)
	strict := sess.ver.Protocol == ProtocolVersion
	secretEnc, challengeEnc, err := readLoginKeyBody(r)
	if err != nil {
		if strict {
			s.sendLoginPacketDecodeError(sess, "key", "ServerboundKeyPacket", 0)
		}
		return [16]byte{}, nil, false
	}
	if extra := r.Remaining(); strict && extra != 0 {
		s.sendLoginPacketDecodeError(sess, "key", "ServerboundKeyPacket", extra)
		return [16]byte{}, nil, false
	}
	invalidKey := func() ([16]byte, []profileProperty, bool) {
		if strict {
			s.sendLoginProtocolError(sess, "java.lang.IllegalStateException: Protocol error")
		} else {
			s.sendLoginDisconnect(sess, `{"text":"Protocol error"}`)
		}
		return [16]byte{}, nil, false
	}
	// ServerboundKeyPacket.isChallengeValid: RSA-decrypt the echo and
	// compare; a mismatch is vanilla's "Protocol error" disconnect.
	gotChallenge, err := rsa.DecryptPKCS1v15(rand.Reader, priv, challengeEnc)
	if err != nil || string(gotChallenge) != string(challenge[:]) {
		return invalidKey()
	}
	secret, err := rsa.DecryptPKCS1v15(rand.Reader, priv, secretEnc)
	if err != nil || len(secret) != 16 {
		return invalidKey()
	}
	// Java renders the SHA-1 of the empty server ID, secret key and
	// public key as a signed, two's-complement integer in hexadecimal.
	h := sha1.New()
	h.Write(secret)
	h.Write(pubDER)
	digest := h.Sum(nil)
	sessionHash := new(big.Int).SetBytes(digest)
	if digest[0]&0x80 != 0 {
		sessionHash.Sub(sessionHash, new(big.Int).Lsh(big.NewInt(1), sha1.Size*8))
	}
	serverID := sessionHash.Text(16)

	// Connection.setEncryptionKey: both directions switch to AES/CFB8
	// immediately after the key packet — compression and login success
	// then travel inside the encrypted stream.
	cr, cw, err := protocol.CipherStreams(sess.conn, sess.conn, secret)
	if err != nil {
		return [16]byte{}, nil, false
	}
	sess.pr = protocol.NewReader(cr)
	sess.wmu.Lock()
	sess.pw = protocol.NewWriter(cw)
	sess.wmu.Unlock()

	uuid, props, ok := s.verifyProfile(sess, name, serverID)
	if !ok {
		return [16]byte{}, nil, false
	}
	return uuid, props, true
}

// verifyProfile performs the session-server hasJoined lookup and maps
// the returned profile onto the session's identity.
func (s *Server) verifyProfile(sess *Session, name, serverID string) ([16]byte, []profileProperty, bool) {
	const rejected = `{"translate":"multiplayer.disconnect.unverified_username"}`
	const unavailable = `{"translate":"multiplayer.disconnect.authservers_down"}`
	disconnect := func(reason string) ([16]byte, []profileProperty, bool) {
		s.sendLoginDisconnect(sess, reason)
		return [16]byte{}, nil, false
	}
	base := s.HasJoinedURL
	if base == "" {
		base = mojangHasJoined
	}
	endpoint, err := url.Parse(base)
	if err != nil {
		return disconnect(unavailable)
	}
	query := endpoint.Query()
	query.Set("username", name)
	query.Set("serverId", serverID)
	query.Del("ip")
	if peer, ok := sess.conn.RemoteAddr().(*net.TCPAddr); s.PreventProxyConnections && ok && peer.IP != nil {
		query.Set("ip", peer.IP.String())
	}
	endpoint.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(s.runtimeCtx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return disconnect(unavailable)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(request)
	if err != nil {
		return disconnect(unavailable)
	}
	defer resp.Body.Close()
	const maxProfileBody = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxProfileBody+1))
	if err != nil {
		return disconnect(unavailable)
	}
	if resp.StatusCode >= http.StatusInternalServerError {
		var failure struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &failure) == nil {
			switch failure.Error {
			case "ForbiddenOperationException", "multiplayer.access.banned", "FORCED_USERNAME_CHANGE", "InsufficientPrivilegesException":
				return disconnect(rejected)
			}
		}
		return disconnect(unavailable)
	}
	if resp.StatusCode >= http.StatusBadRequest || len(body) > maxProfileBody {
		return disconnect(rejected)
	}
	var prof struct {
		ID         string `json:"id"`
		Properties []struct {
			Name      string  `json:"name"`
			Value     string  `json:"value"`
			Signature *string `json:"signature"`
		} `json:"properties"`
	}
	if json.Unmarshal(body, &prof) != nil {
		return disconnect(rejected)
	}
	u, err := parseProfileUUID(prof.ID)
	if err != nil {
		return disconnect(rejected)
	}
	props := make([]profileProperty, 0, len(prof.Properties))
	for _, pp := range prof.Properties {
		props = append(props, profileProperty{name: pp.Name, value: pp.Value, signature: pp.Signature})
	}
	return u, props, true
}

// parseProfileUUID reads a hasJoined id — Mojang writes the UUID
// without dashes.
func parseProfileUUID(id string) ([16]byte, error) {
	var u [16]byte
	if len(id) != 32 {
		return u, fmt.Errorf("profile id %q", id)
	}
	_, err := hex.Decode(u[:], []byte(id))
	return u, err
}
