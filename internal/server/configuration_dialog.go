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
	body, err := encodeDialogBody(dialog)
	if err != nil {
		return false, err
	}
	return s.sendConfigurationDialog(name, IDConfigShowDialog, body), nil
}

// ShowPlayDialog sends an inline definition to the named 26.2 client in Play.
// Pass the dialog as one unnamed NBT compound. The result reports whether
// the packet was queued.
func (s *Server) ShowPlayDialog(name string, dialog []byte) (bool, error) {
	body, err := encodeDialogBody(dialog, 0) // Direct dialog holder.
	if err != nil {
		return false, err
	}
	return s.sendPlayDialog(name, LatestVersion().IDs.PlayShowDialog, body), nil
}

func encodeDialogBody(dialog []byte, prefix ...byte) ([]byte, error) {
	if len(dialog) == 0 || dialog[0] != nbt.TagCompound {
		return nil, errors.New("dialog requires an unnamed NBT compound")
	}
	if len(dialog) >= protocol.MaxInflatedLen-len(prefix) {
		return nil, protocol.ErrPacketTooLarge
	}
	body := make([]byte, len(prefix)+len(dialog))
	copy(body, prefix)
	copy(body[len(prefix):], dialog)
	r := bytes.NewReader(body[len(prefix):])
	if err := nbt.ValidateOptionalUnnamed(r, protocol.MaxInflatedLen, 512); err != nil {
		return nil, err
	}
	if r.Len() != 0 {
		return nil, errors.New("trailing bytes after dialog")
	}
	return body, nil
}

// ClearConfigurationDialog closes the named client's dialog during initial
// Configuration. The result reports whether the packet was queued.
func (s *Server) ClearConfigurationDialog(name string) bool {
	return s.sendConfigurationDialog(name, IDConfigClearDialog, nil)
}

// ClearPlayDialog closes the named 26.2 client's dialog in Play.
func (s *Server) ClearPlayDialog(name string) bool {
	return s.sendPlayDialog(name, LatestVersion().IDs.PlayClearDialog, nil)
}

func (s *Server) sendConfigurationDialog(name string, id int32, body []byte) bool {
	var sent bool
	s.simulationAction(func() {
		sess := s.findCommonSessionByName(name)
		if sess == nil || sess.state.Load() != StateConfiguration || sess.ver.Protocol != ProtocolVersion {
			return
		}
		sent = sess.writeConfigurationBroadcast(id, body)
	})
	return sent
}

func (s *Server) sendPlayDialog(name string, id int32, body []byte) bool {
	var sent bool
	s.simulationAction(func() {
		sess := s.findSessionByName(name)
		if sess != nil && sess.state.Load() == StatePlay && sess.ver.Protocol == ProtocolVersion {
			sent = sess.write(id, body) == nil
		}
	})
	return sent
}
