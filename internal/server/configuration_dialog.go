package server

import (
	"bytes"
	"errors"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
)

// ShowConfigurationDialog sends a 26.2 dialog definition to the named
// connection during initial Configuration. Pass the dialog as one unnamed
// NBT compound. The result reports whether the packet was queued.
func (s *Server) ShowConfigurationDialog(name string, dialog []byte) (bool, error) {
	if len(dialog) == 0 || dialog[0] != nbt.TagCompound {
		return false, errors.New("configuration dialog requires an unnamed NBT compound")
	}
	if len(dialog) >= protocol.MaxInflatedLen {
		return false, protocol.ErrPacketTooLarge
	}
	body := bytes.Clone(dialog)
	r := bytes.NewReader(body)
	if err := nbt.ValidateOptionalUnnamed(r, protocol.MaxInflatedLen, 512); err != nil {
		return false, err
	}
	if r.Len() != 0 {
		return false, errors.New("trailing bytes after configuration dialog")
	}
	return s.sendConfigurationDialog(name, IDConfigShowDialog, body), nil
}

// ClearConfigurationDialog closes the named client's dialog during initial
// Configuration. The result reports whether the packet was queued.
func (s *Server) ClearConfigurationDialog(name string) bool {
	return s.sendConfigurationDialog(name, IDConfigClearDialog, nil)
}

func (s *Server) sendConfigurationDialog(name string, id int32, body []byte) bool {
	var sent bool
	s.simulationAction(func() {
		sess := s.findSessionByName(name)
		if sess == nil || sess.state.Load() != StateConfiguration || sess.ver.Protocol != ProtocolVersion {
			return
		}
		sent = sess.writeConfigurationBroadcast(id, body)
	})
	return sent
}
