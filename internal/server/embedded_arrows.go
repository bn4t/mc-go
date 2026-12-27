package server

import "mc-go/internal/protocol"

type embeddedArrows struct {
	count int32
	delay int32
}

// Only the first tick of a new countdown samples the count. More
// hits before that countdown expires do not move the deadline.
func (a *embeddedArrows) tick() bool {
	if a.count == 0 {
		return false
	}
	if a.delay <= 0 {
		a.delay = 20 * (30 - a.count)
	}
	a.delay--
	if a.delay > 0 {
		return false
	}
	a.count--
	return true
}

func (a embeddedArrows) writeChange(b *protocol.Buffer, last int32) {
	if a.count != last {
		b.Byte(12)
		b.Byte(1)
		b.VarInt(a.count)
	}
}

// A rider can receive a living tick even while the world is frozen.
// Tracker passes on their own never age an embedded arrow.
func (e *Entity) beginLivingTick() {
	e.livingEffectTickSerial++
	if e.embedded.tick() {
		e.MetaDirty = true
	}
}
