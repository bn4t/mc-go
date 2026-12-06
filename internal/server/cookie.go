package server

import (
	"encoding/json"
	"strings"

	"mc-go/internal/protocol"
)

const maxCookiePayload = 5120

func validCookieResponse(data []byte) bool {
	r := protocol.NewPacketReader(data)
	key, err := r.String()
	if err != nil || !validCookieKey(key) {
		return false
	}
	present, err := r.Byte()
	if err != nil {
		return false
	}
	if present == 0 {
		return r.Remaining() == 0
	}
	size, err := r.VarInt()
	return err == nil && size >= 0 && size <= maxCookiePayload && int(size) == r.Remaining()
}

func validCookieKey(key string) bool {
	namespace, path, qualified := strings.Cut(key, ":")
	if !qualified {
		namespace, path = "", namespace
	}
	allowed := func(char rune) bool {
		return char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || strings.ContainsRune("_.-", char)
	}
	return !strings.ContainsFunc(namespace, func(char rune) bool { return !allowed(char) }) &&
		!strings.ContainsFunc(path, func(char rune) bool { return char != '/' && !allowed(char) })
}

func unsolicitedCookieReason(data []byte) component {
	if !validCookieResponse(data) {
		return translatable("disconnect.genericReason", "Invalid Cookie Response")
	}
	return translatable("multiplayer.disconnect.unexpected_query_response")
}

func (s *Server) rejectLoginCookieResponse(sess *Session, packet protocol.Packet) bool {
	if packet.ID != IDLoginCookieResponse || sess.clientProto.Load() != ProtocolVersion {
		return false
	}
	reason := unsolicitedCookieReason(packet.Data)
	wireReason := map[string]any{"translate": reason.translate}
	if len(reason.with) > 0 {
		wireReason["with"] = reason.with
	}
	encoded, _ := json.Marshal(wireReason)
	s.sendLoginDisconnect(sess, string(encoded))
	return true
}
