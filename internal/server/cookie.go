package server

import (
	"encoding/json"
	"errors"
	"strings"

	"mc-go/internal/protocol"
)

const maxCookiePayload = 5120

// StoreClientCookie sends a cookie to a named 26.2 client during initial
// Configuration or Play. The result reports whether the packet was queued.
func (s *Server) StoreClientCookie(name, key string, value []byte) (bool, error) {
	if strings.HasPrefix(key, ":") {
		key = "minecraft" + key
	} else {
		key = normalizeID(key)
	}
	if len(key) > protocol.MaxStringLen || !validJavaIdentifier(key) {
		return false, errors.New("invalid Java cookie key")
	}
	if len(value) > maxCookiePayload {
		return false, errors.New("Java cookie value exceeds 5120 bytes")
	}
	var body protocol.Buffer
	body.String(key)
	body.VarInt(int32(len(value)))
	body.Raw(value)
	ids := LatestVersion().IDs
	var sent bool
	s.simulationAction(func() {
		if sess := s.findSessionByName(name); sess != nil {
			sent = sess.writeCommon776(ids.ConfigStoreCookie, ids.PlayStoreCookie, body.Bytes())
		}
	})
	return sent, nil
}

func validCookieResponse(data []byte) bool {
	r := protocol.NewPacketReader(data)
	key, err := r.String()
	if err != nil || !validJavaIdentifier(key) {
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

func unsolicitedCookieReason(data []byte) component {
	if !validCookieResponse(data) {
		return translatable("disconnect.genericReason", "Invalid Cookie Response")
	}
	return translatable("multiplayer.disconnect.unexpected_query_response")
}

func (s *Server) rejectLoginCookieResponse(sess *Session, packet protocol.Packet) bool {
	if packet.ID != IDLoginCookieResponse {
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
