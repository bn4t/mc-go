package server

import (
	"errors"

	"mc-go/internal/protocol"
)

const mapSide = 128

// ClientMapUpdate describes a Map Item Data packet. Nil Decorations preserves
// existing decorations, and a non-nil empty slice clears them. Nil Patch
// preserves the existing colors.
type ClientMapUpdate struct {
	ID          int32
	Scale       byte
	Locked      bool
	Decorations []ClientMapDecoration
	Patch       *ClientMapPatch
}

// ClientMapDecoration is a registered marker expressed in signed map coordinates.
// Label is an optional NBT text component.
type ClientMapDecoration struct {
	Type     string
	X, Y     int8
	Rotation byte
	Label    any
}

// ClientMapPatch is a rectangle in the 128-by-128 map, with one palette byte
// per pixel ordered across each row.
type ClientMapPatch struct {
	StartX, StartY int
	Width, Height  int
	Colors         []byte
}

// SendClientMapUpdate queues a map update for the named 26.2 client in Play.
func (s *Server) SendClientMapUpdate(name string, update ClientMapUpdate) (bool, error) {
	profile, ok := javaProfileFor(ProtocolVersion)
	if !ok {
		return false, ErrIncompleteJavaProfile
	}
	body, err := encodeClientMapUpdate(profile, update)
	if err != nil {
		return false, err
	}
	return s.sendNamedPlayPacket776(name, LatestVersion().IDs.PlayMapItemData, body), nil
}

func encodeClientMapUpdate(profile *javaProfile, update ClientMapUpdate) ([]byte, error) {
	var b protocol.Buffer
	b.VarInt(update.ID)
	b.Byte(update.Scale)
	b.Bool(update.Locked)
	b.Bool(update.Decorations != nil)
	if update.Decorations != nil {
		if len(update.Decorations) > protocol.MaxPacketLen/5 {
			return nil, protocol.ErrPacketTooLarge
		}
		b.VarInt(int32(len(update.Decorations)))
		for _, marker := range update.Decorations {
			id, err := profile.builtinRegistryID("minecraft:map_decoration_type", normalizeID(marker.Type))
			if err != nil {
				return nil, err
			}
			b.VarInt(id)
			b.Byte(byte(marker.X))
			b.Byte(byte(marker.Y))
			b.Byte(marker.Rotation)
			b.Bool(marker.Label != nil)
			if marker.Label != nil {
				if err := writeClientTextComponent(&b, marker.Label); err != nil {
					return nil, err
				}
			}
			if b.Len() > protocol.MaxPacketLen-2 {
				return nil, protocol.ErrPacketTooLarge
			}
		}
	}
	if patch := update.Patch; patch != nil {
		if patch.Width <= 0 || patch.Width > mapSide || patch.Height <= 0 || patch.Height > mapSide ||
			patch.StartX < 0 || patch.StartX > mapSide-patch.Width || patch.StartY < 0 || patch.StartY > mapSide-patch.Height ||
			len(patch.Colors) != patch.Width*patch.Height {
			return nil, errors.New("invalid Java map color rectangle")
		}
		b.Byte(byte(patch.Width))
		b.Byte(byte(patch.Height))
		b.Byte(byte(patch.StartX))
		b.Byte(byte(patch.StartY))
		b.VarInt(int32(len(patch.Colors)))
		b.Raw(patch.Colors)
	} else {
		b.Byte(0)
	}
	if b.Len() > protocol.MaxPacketLen-2 {
		return nil, protocol.ErrPacketTooLarge
	}
	return b.Bytes(), nil
}
