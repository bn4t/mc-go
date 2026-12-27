package server

import "mc-go/internal/protocol"

// The victim gets private effect changes immediately. The shared
// particle list reflects what survives the player's living tick.
type playerEffectDisplay struct {
	particles []byte
	ambient   bool
	refresh   bool
}

func (v playerEffectDisplay) particlesChanged(old playerEffectDisplay) bool {
	return !bytesEq(v.particles, old.particles) || v.refresh && len(v.particles) > 0
}

func (v playerEffectDisplay) changed(old playerEffectDisplay) bool {
	return v.ambient != old.ambient || v.particlesChanged(old)
}

func (v playerEffectDisplay) writeChange(b *protocol.Buffer, old playerEffectDisplay) {
	if v.particlesChanged(old) {
		appendEffectParticles(b, v.particles)
	}
	if v.ambient != old.ambient {
		b.Byte(11)
		b.Byte(8)
		b.Bool(v.ambient)
	}
}
