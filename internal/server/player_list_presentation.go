package server

import (
	"bytes"

	"mc-go/internal/protocol"
)

type playerListPresentation struct {
	display  []byte
	priority int32
	listed   bool
}

// Leave room for the packet ID, compression header and zlib block overhead.
const maxPlayerInfoBody = protocol.MaxPacketLen - 1024

// SetPlayerListPresentation updates a player's tab-list visibility, display
// name and order. A nil display restores the profile name. The settings apply
// to existing viewers and players who join later in the same session.
func (s *Server) SetPlayerListPresentation(name string, listed bool, display any, priority int32) (bool, error) {
	var encoded bytes.Buffer
	if display != nil {
		if err := writeClientTextComponent(&encoded, display); err != nil {
			return false, err
		}
		if encoded.Len() > maxPlayerInfoBody {
			return false, protocol.ErrPacketTooLarge
		}
	}
	var changed bool
	var updateErr error
	s.simulationAction(func() {
		sess := s.findSessionByName(name)
		if sess == nil || sess.state.Load() != StatePlay || sess.ver.Protocol != ProtocolVersion {
			return
		}
		entry := selfEntry(sess)
		entry.display, entry.priority, entry.listed = encoded.Bytes(), priority, listed
		if len(encodePlayerInfoAdd([]playerEntry{entry})) > maxPlayerInfoBody {
			updateErr = protocol.ErrPacketTooLarge
			return
		}
		sess.listPresentation = &playerListPresentation{display: entry.display, priority: priority, listed: listed}
		var body protocol.Buffer
		body.Byte(infoListed | infoName | infoPriority)
		body.VarInt(1)
		body.UUID(sess.getUUID())
		body.Bool(listed)
		writePlayerInfoDisplay(&body, encoded.Bytes(), priority)
		s.broadcastPlayerInfoUpdate(body.Bytes())
		changed = true
	})
	return changed, updateErr
}

func writePlayerInfoDisplay(body *protocol.Buffer, display []byte, priority int32) {
	body.Bool(display != nil)
	body.Raw(display)
	body.VarInt(priority)
}
