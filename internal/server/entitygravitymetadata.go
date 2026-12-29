package server

import "mc-go/internal/protocol"

// Entity's DATA_NO_GRAVITY is index5, Boolean serializer8. Pairing
// packs its non-default value without consuming the pending dirty set.
func entityNoGravityPack(b *protocol.Buffer, e *Entity) {
	if e.NoGravity {
		b.Byte(5)
		b.Byte(8)
		b.Bool(true)
	}
}

func (e *Entity) hasNoGravityMetadataChange() bool {
	return e.noGravityDirty || e.NoGravity != e.noGravitySent
}

func (e *Entity) setNoGravity(value bool) {
	if e.NoGravity != value {
		e.NoGravity = value
		e.noGravityDirty = true
		if e.javaPlayer != nil && e.javaPlayer.server != nil {
			e.javaPlayer.server.markPlayerBaseMetaDirty(e.ID)
		}
	}
}

func entityNoGravityDirty(b *protocol.Buffer, e *Entity) {
	if !e.hasNoGravityMetadataChange() {
		return
	}
	b.Byte(5)
	b.Byte(8)
	b.Bool(e.NoGravity)
	e.noGravitySent = e.NoGravity
	e.noGravityDirty = false
}

func (e *Entity) hasBaseMetadataChange() bool {
	return e.baseNameDirty || e.baseNameVisibleDirty || e.baseSilentDirty || e.hasNoGravityMetadataChange()
}

// Family payloads already have their terminator; an otherwise empty
// family still needs one when the base flag is its only metadata.
func withEntityBaseMetadata(body []byte, e *Entity, dirty bool) []byte {
	var b protocol.Buffer
	// Names precede the base flags, which in turn precede the
	// family fields. A pairing read leaves pending updates intact.
	named, visibility, silent := e.baseNameDirty, e.baseNameVisibleDirty, e.baseSilentDirty
	if !dirty {
		name, _ := EntityTypeName(e.Type)
		supportsName := isBoatEntityName(name) || isMinecartName(name) || name == "tnt"
		named = supportsName && e.CustomName != ""
		visibility = supportsName && e.CustomNameVisible
		silent = e.Silent && (supportsName || name == "firework_rocket")
	}
	if named {
		b.Byte(2)
		b.Byte(6)
		b.Bool(e.CustomName != "")
		if e.CustomName != "" {
			b.Raw(commandMinecartComponentContent(storedComponentArg(e.CustomName, e.CustomNameComp)))
		}
		if dirty {
			e.baseNameDirty = false
		}
	}
	if visibility {
		b.Byte(3)
		b.Byte(8)
		b.Bool(e.CustomNameVisible)
		if dirty {
			e.baseNameVisibleDirty = false
		}
	}
	if silent {
		b.Byte(4)
		b.Byte(8)
		b.Bool(e.Silent)
		if dirty {
			e.baseSilentDirty = false
		}
	}
	if dirty {
		entityNoGravityDirty(&b, e)
	} else {
		entityNoGravityPack(&b, e)
	}
	if b.Len() == 0 {
		return body
	}
	if len(body) == 0 {
		b.Byte(0xff)
	} else {
		b.Raw(body)
	}
	return b.Bytes()
}
