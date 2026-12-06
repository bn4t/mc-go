package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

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

// ClientResourcePack describes a resource-pack offer. Prompt is an optional
// NBT text component. SHA1 is the pack's optional hash.
type ClientResourcePack struct {
	ID       [16]byte
	URL      string
	SHA1     string
	Required bool
	Prompt   any
}

// PushClientResourcePack offers a resource pack to a named 26.2 client in
// initial Configuration or Play. The result reports whether it was queued.
func (s *Server) PushClientResourcePack(name string, pack ClientResourcePack) (bool, error) {
	if !utf8.ValidString(pack.URL) || parseServerLink(pack.URL) == "" {
		return false, errors.New("invalid Java resource pack URL")
	}
	if !utf8.ValidString(pack.SHA1) || javaStringLength(pack.SHA1) > 40 {
		return false, errors.New("invalid Java resource pack hash")
	}
	var prompt bytes.Buffer
	if pack.Prompt != nil {
		if err := writeClientTextComponent(&prompt, pack.Prompt); err != nil {
			return false, err
		}
	}
	body := resourcePackPushBody(pack.ID, pack.URL, pack.SHA1, pack.Required, prompt.Bytes())
	if len(body) > protocol.MaxPacketLen-3 {
		return false, protocol.ErrPacketTooLarge
	}
	ids := LatestVersion().IDs
	var sent bool
	s.simulationAction(func() {
		if sess := s.findSessionByName(name); sess != nil {
			sent = sess.writeCommon776(ids.ConfigResourcePackPush, ids.PlayResourcePackPush, body)
		}
	})
	return sent, nil
}

// PopResourcePack asks connected 26.2 clients to remove the pack with id.
// A nil id removes every server resource pack from each recipient.
func (s *Server) PopResourcePack(id *[16]byte) {
	var body protocol.Buffer
	body.Bool(id != nil)
	if id != nil {
		body.UUID(*id)
	}
	ids := LatestVersion().IDs
	s.simulationAction(func() {
		s.sessions.Range(func(_, value any) bool {
			sess := value.(*Session)
			sess.writeCommon776(ids.ConfigResourcePackPop, ids.PlayResourcePackPop, body.Bytes())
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

	return resourcePackPushBody(id, settings.url, hash, settings.required, prompt)
}

func resourcePackPushBody(id [16]byte, url, hash string, required bool, prompt []byte) []byte {
	var body protocol.Buffer
	body.UUID(id)
	writeJavaString(&body, url)
	writeJavaString(&body, hash)
	body.Bool(required)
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
