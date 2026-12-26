package server

import (
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// A present air state and an absent state both encode as zero. They
// have different save tags and changing between them dirties index 11.
type minecartDisplay struct {
	state                   world.Block
	present                 bool
	offset                  int32
	stateDirty, offsetDirty bool
}

func cartDefaultOffset(name string) int32 {
	switch name {
	case "chest_minecart":
		return 8
	case "hopper_minecart":
		return 1
	default:
		return 6
	}
}

func (e *Entity) loadCartDisplay(name string, fields map[string]any) {
	state, ok := readEntityBlockState(fields["DisplayState"])
	def := cartDefaultOffset(name)
	offset, valid := numericNBTElement[int32](fields["DisplayOffset"])
	if !valid {
		offset = def
	}
	if e.cartDisplay == nil {
		if !ok && offset == def {
			return
		}
		e.cartDisplay = &minecartDisplay{offset: def}
	}
	d := e.cartDisplay
	if d.state != state || d.present != ok {
		d.stateDirty = true
		d.state, d.present = state, ok
	}
	if d.offset != offset {
		d.offsetDirty = true
		d.offset = offset
	}
}

func (e *Entity) saveCartDisplay(name string, fields map[string]any) {
	if d := e.cartDisplay; d != nil {
		if d.present {
			fields["DisplayState"] = saveEntityBlockState(d.state)
		}
		if d.offset != cartDefaultOffset(name) {
			fields["DisplayOffset"] = d.offset
		}
	}
}

func (d *minecartDisplay) write(b *protocol.Buffer, state, offset bool) {
	if state {
		b.Byte(11)
		b.Byte(15)
		b.VarInt(blockState(d.state))
	}
	if offset {
		b.Byte(12)
		b.Byte(1)
		b.VarInt(d.offset)
	}
}
