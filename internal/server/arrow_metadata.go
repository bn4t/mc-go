package server

import "mc-go/internal/protocol"

func shaftType(id int32) bool {
	name, _ := EntityTypeName(id)
	return name == "arrow" || name == "spectral_arrow" || name == "trident"
}

type shaftMetadata struct {
	frozen int32
	crit   bool
	pierce byte
	ground bool
}

func (e *Entity) shaftFields() shaftMetadata {
	return shaftMetadata{frozen: e.TicksFrozen, crit: e.arrowCrit, pierce: byte(e.arrowPierce), ground: e.arrowStuck || e.tridentStuck}
}

// Pairing shows the non-default fields without consuming the first
// tracked update. The same contact can clear crit and pierce while
// setting inGround, in that order, in a single packet.
func (e *Entity) shaftMetadata(dirty bool) []byte {
	current := e.shaftFields()
	var previous shaftMetadata
	if dirty {
		previous, e.arrowSent = e.arrowSent, current
	}
	var b protocol.Buffer
	if current.frozen != previous.frozen {
		b.Byte(7)
		b.Byte(1)
		b.VarInt(current.frozen)
	}
	if current.crit != previous.crit {
		b.Byte(8)
		b.Byte(0)
		b.Bool(current.crit)
	}
	if current.pierce != previous.pierce {
		b.Byte(9)
		b.Byte(0)
		b.Byte(current.pierce)
	}
	if current.ground != previous.ground {
		b.Byte(10)
		b.Byte(8)
		b.Bool(current.ground)
	}
	if b.Len() == 0 {
		return nil
	}
	b.Byte(0xff)
	return b.Bytes()
}
