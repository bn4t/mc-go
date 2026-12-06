package server

import (
	"encoding/json"
	"strings"

	"mc-go/internal/protocol"
)

type resourcePackSettings struct {
	url, id, sha1, legacyHash, prompt string
	required                          bool
}

const (
	resourcePackDeclined   = 1
	resourcePackAccepted   = 3
	resourcePackDownloaded = 4
	resourcePackDiscarded  = 7
)

const requiredResourcePackDisconnect = "multiplayer.requiredTexturePrompt.disconnect"

// PopResourcePack asks connected 26.2 clients to remove the pack with id.
// A nil id removes every server resource pack from each recipient.
func (s *Server) PopResourcePack(id *[16]byte) {
	var body protocol.Buffer
	body.Bool(id != nil)
	if id != nil {
		body.UUID(*id)
	}
	s.simulationAction(func() {
		s.sessions.Range(func(_, value any) bool {
			sess := value.(*Session)
			stage := sess.state.Load()
			if (stage != StatePlay && stage != StateConfiguration) || sess.ver.Protocol != ProtocolVersion {
				return true
			}
			switch stage {
			case StatePlay:
				_ = sess.write(sess.ids().PlayResourcePackPop, body.Bytes())
			case StateConfiguration:
				sess.configBroadcastMu.Lock()
				if sess.configBroadcastOpen {
					_ = sess.write(sess.ids().ConfigResourcePackPop, body.Bytes())
				}
				sess.configBroadcastMu.Unlock()
			}
			return true
		})
	})
}

func (settings resourcePackSettings) requiresPack() bool {
	return settings.required && len(settings.pushBody()) != 0
}

func (settings resourcePackSettings) pushBody() []byte {
	if settings.url == "" || len(settings.url) > protocol.MaxStringLen {
		return nil
	}
	id := nameUUID(settings.url)
	if settings.id != "" {
		parsed, err := parseProfileUUID(strings.ReplaceAll(settings.id, "-", ""))
		if err != nil || !strings.EqualFold(dashUUID(parsed), settings.id) {
			return nil
		}
		id = parsed
	}
	hash := settings.sha1
	if hash == "" {
		hash = settings.legacyHash
	}
	if len(hash) > 40 {
		return nil
	}
	var prompt []byte
	if json.Valid([]byte(settings.prompt)) {
		value, _, err := parseComponentArg(settings.prompt)
		if err == nil {
			switch value.(type) {
			case string, map[string]any:
				prompt = componentBytes(value)
			}
		}
	}

	var body protocol.Buffer
	body.UUID(id)
	body.String(settings.url)
	body.String(hash)
	body.Bool(settings.required)
	body.Bool(len(prompt) != 0)
	body.Raw(prompt)
	return body.Bytes()
}

func parseResourcePackResponse(data []byte) (int32, bool) {
	reader := protocol.NewPacketReader(data)
	if _, err := reader.UUID(); err != nil {
		return 0, false
	}
	action, err := reader.VarInt()
	return action, err == nil && action >= 0 && action <= resourcePackDiscarded && reader.Remaining() == 0
}

func (s *Server) configureResourcePack(sess *Session) bool {
	body := s.resourcePack.pushBody()
	if len(body) == 0 {
		return true
	}
	if err := sess.write(sess.ids().ConfigResourcePackPush, body); err != nil {
		return false
	}
	for {
		packet, err := sess.pr.ReadPacket()
		if err != nil {
			return false
		}
		if packet.ID != sess.ids().ConfigResourcePackSB {
			if !s.handleConfigurationPacket(sess, packet) {
				return false
			}
			continue
		}
		action, ok := parseResourcePackResponse(packet.Data)
		if !ok {
			s.disconnectConfiguration(sess, translatable("disconnect.genericReason", "Invalid Resource Pack response"))
			return false
		}
		if action == resourcePackDeclined && s.resourcePack.required {
			s.disconnectConfiguration(sess, translatable(requiredResourcePackDisconnect))
			return false
		}
		if action != resourcePackAccepted && action != resourcePackDownloaded {
			return true
		}
	}
}
