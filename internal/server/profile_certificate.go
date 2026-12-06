package server

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"mc-go/internal/protocol"
)

const mojangProfileKeySet = "https://api.minecraftservices.com/publickeys"

type certificateKeyCache struct {
	mu        sync.Mutex
	keys      []*rsa.PublicKey
	next      time.Time
	failures  int
	available atomic.Bool
}

func (s *Server) secureProfilesConfigured(version int32) bool {
	return version == ProtocolVersion && s.OnlineMode && s.EnforceSecureProfile
}

func (s *Server) secureProfilesRequired(version int32) bool {
	return s.secureProfilesConfigured(version) && s.profileKeys.available.Load()
}

// prepareChatSessionUpdate runs on the connection reader before the
// simulation action. Fetching service keys can wait on network I/O.
func (s *Server) prepareChatSessionUpdate(p protocol.Packet) playHandler {
	key, ok := decodeChatSession(p.Data, true)
	if !ok {
		return func(s *Server, sess *Session, _ protocol.Packet) {
			s.disconnectWithComponent(sess, translatable("disconnect.genericReason", "Invalid Chat Session Update"))
		}
	}
	keys := s.profileCertificateKeys()
	return func(s *Server, sess *Session, _ protocol.Packet) {
		s.applyVerifiedChatSession(sess, &key, keys)
	}
}

func (s *Server) profileCertificateKeys() []*rsa.PublicKey {
	cache := &s.profileKeys
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if time.Now().Before(cache.next) {
		return cache.keys
	}
	endpoint := s.ProfileKeySetURL
	if endpoint == "" {
		endpoint = mojangProfileKeySet
	}
	keys, err := fetchProfileCertificateKeys(s.runtimeCtx, endpoint)
	if err == nil {
		cache.keys = keys
		cache.available.Store(len(keys) != 0)
		cache.failures = 0
		cache.next = time.Now().Add(24 * time.Hour)
	} else {
		delay := 5 * time.Minute << cache.failures
		cache.failures = min(cache.failures+1, 6)
		cache.next = time.Now().Add(delay)
	}
	return cache.keys
}

func fetchProfileCertificateKeys(ctx context.Context, endpoint string) ([]*rsa.PublicKey, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	client := http.Client{Timeout: 3 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("player certificate key service rejected the request")
	}
	const maxKeySetBody = 1 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, maxKeySetBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxKeySetBody {
		return nil, errors.New("player certificate key set exceeded the size limit")
	}
	var keySet struct {
		CertificateKeys []struct {
			PublicKey []byte `json:"publicKey"`
		} `json:"playerCertificateKeys"`
	}
	if err := json.Unmarshal(body, &keySet); err != nil {
		return nil, err
	}
	keys := make([]*rsa.PublicKey, 0, len(keySet.CertificateKeys))
	for _, row := range keySet.CertificateKeys {
		parsed, err := x509.ParsePKIXPublicKey(row.PublicKey)
		if err != nil {
			return nil, err
		}
		key, ok := parsed.(*rsa.PublicKey)
		if !ok {
			return nil, errors.New("player certificate service key is not RSA")
		}
		keys = append(keys, key)
	}
	return keys, nil
}

func (s *Server) applyVerifiedChatSession(sess *Session, offered *chatSessionKey, keys []*rsa.PublicKey) {
	if sess.gone() {
		return
	}
	if previous := sess.chatSession; previous != nil {
		if offered.ExpiresAt == previous.ExpiresAt && bytes.Equal(offered.PublicKey, previous.PublicKey) &&
			bytes.Equal(offered.Signature, previous.Signature) {
			return
		}
		if offered.ExpiresAt < previous.ExpiresAt {
			s.disconnectWithComponent(sess, translatable("multiplayer.disconnect.expired_public_key"))
			return
		}
	}
	if len(keys) == 0 {
		return
	}
	var payload protocol.Buffer
	payload.UUID(sess.getUUID())
	payload.Long(offered.ExpiresAt)
	payload.Raw(offered.PublicKey)
	digest := sha1.Sum(payload.Bytes())
	for _, serviceKey := range keys {
		if rsa.VerifyPKCS1v15(serviceKey, crypto.SHA1, digest[:], offered.Signature) == nil {
			sess.chatSession = offered
			sess.signedChat = signedChatChain{}
			s.broadcastPlayerInfoChat(sess)
			return
		}
	}
	s.disconnectWithComponent(sess, translatable("multiplayer.disconnect.invalid_public_key_signature"))
}
