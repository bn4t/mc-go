package server

import (
	"errors"
	"strings"

	"mc-go/internal/protocol"
)

// SendClientCustomPayload queues a plugin-channel payload for a named 26.2
// client in initial Configuration or Play. Payload is the channel-specific
// wire body following the channel identifier.
func (s *Server) SendClientCustomPayload(name, channel string, payload []byte) (bool, error) {
	if strings.HasPrefix(channel, ":") {
		channel = "minecraft" + channel
	} else {
		channel = normalizeID(channel)
	}
	if len(channel) > protocol.MaxStringLen || !validJavaIdentifier(channel) {
		return false, errors.New("invalid Java plugin channel")
	}
	if len(payload) > 1<<20 {
		return false, protocol.ErrPacketTooLarge
	}
	var body protocol.Buffer
	body.String(channel)
	body.Raw(payload)
	ids := LatestVersion().IDs
	var sent bool
	s.simulationAction(func() {
		if sess := s.findCommonSessionByName(name); sess != nil {
			sent = sess.writeCommon776(ids.ConfigPluginMessageCB, ids.PlayCustomPayloadCB, body.Bytes())
		}
	})
	return sent, nil
}

// ResetConfigurationChat clears retained chat for a named 26.2 client before
// the server finishes initial Configuration.
func (s *Server) ResetConfigurationChat(name string) bool {
	var sent bool
	s.simulationAction(func() {
		sess := s.findCommonSessionByName(name)
		if sess != nil && sess.state.Load() == StateConfiguration && sess.ver.Protocol == ProtocolVersion {
			sent = sess.writeConfigurationBroadcast(sess.ids().ConfigResetChat, nil)
		}
	})
	return sent
}

// DeleteClientChat asks a named 26.2 client in Play to remove a signed chat
// message. The recipient's signature cache determines the wire representation.
func (s *Server) DeleteClientChat(name string, signature [256]byte) bool {
	var sent bool
	s.simulationAction(func() {
		sess := s.findSessionByName(name)
		if sess != nil && sess.state.Load() == StatePlay && sess.ver.Protocol == ProtocolVersion {
			var body protocol.Buffer
			sess.chatDelivery.writePackedSignature(&body, (*chatSignature)(&signature))
			sent = sess.write(sess.ids().PlayDeleteChat, body.Bytes()) == nil
		}
	})
	return sent
}
