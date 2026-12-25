package server

import "math"

// The jump command addresses the sending player's controlled mount.
// Its entity field cannot select another rider or another mount.
func (s *Server) vehicleStartJump(sess *Session, power int32) {
	if power <= 0 {
		return
	}
	e, ok := s.entities.GetPtr(sess.riding.Load())
	if !ok || e.Dying || len(e.Passengers) == 0 || e.Passengers[0] != sess.entityID.Load() {
		return
	}
	if e.SaddleItem.Empty() || !mountMayPlace(e, 0, e.SaddleItem) {
		return
	}
	kind, _ := EntityTypeName(e.Type)
	switch kind {
	case "camel", "camel_husk":
		if camelRefuseToMove(e, s.gameTime()) {
			return
		}
		id := sndCamelDash
		if kind == "camel_husk" {
			id = sndCamelHuskDash
		}
		s.mobPositionedSound(e, id, srcNeutral, .8, voicePitchE(e))
		e.setMountDash(true, camelDashTicks)
	case "nautilus", "zombie_nautilus":
		if !s.mountAllowed(kind, e) {
			return
		}
		s.nautilusDashSound(e, kind, "dash")
		e.setMountDash(true, nautilusDashTicks)
	default:
		if !isEquineName(kind) {
			return
		}
		e.EatingHaystack = false
		e.eatingCounter = 0
		e.HorseStanding = true
		e.standCounter = 20
		e.MetaDirty = true
		id := sndHorseJump
		switch kind {
		case "donkey":
			id = sndDonkeyJump
		case "mule":
			id = sndMuleJump
		case "skeleton_horse":
			if s.mobInWater(e) {
				id = sndSkeletonHorseJumpWater
			}
		}
		s.mobPositionedSound(e, id, srcNeutral, .4, 1)
		return
	}
	if d := s.dims[e.Dim]; d != nil {
		s.emitGameEvent(d, "entity_action", e.X, e.Y, e.Z, nil, "")
	}
}

const (
	camelDashTicks    = 55
	nautilusDashTicks = 40
)

func (s *Server) nautilusDashSound(e *Entity, kind, event string) {
	if !s.mobEyeInWater(e, s.dims[e.Dim]) {
		event += "_land"
	}
	if id, ok := SoundEventID("entity." + kind + "." + event); ok {
		s.mobPositionedSound(e, id, srcNeutral, 1, voicePitchE(e))
	}
}

// A repeated start still makes a sound. Only a flag change can arm
// the timer, and never while the previous cooldown is running.
func (e *Entity) setMountDash(active bool, ticks int32) {
	if active == e.Dashing {
		return
	}
	e.Dashing = active
	e.MetaDirty = true
	if e.DashCooldown == 0 {
		e.DashCooldown = ticks
	}
}

// Run once per mount tick, including player frames in a frozen world.
// An airborne camel can remain visibly dashing past the ready sound.
func (s *Server) mountJumpFrame(e *Entity, kind string) {
	if e.standCounter > 0 {
		e.standCounter--
		if e.standCounter == 0 {
			e.HorseStanding = false
			e.MetaDirty = true
		}
	}
	if !e.Dashing && e.DashCooldown == 0 {
		return
	}
	aquatic := nautilusMount(kind)
	if aquatic {
		if e.Dashing && e.DashCooldown < nautilusDashTicks-5 {
			e.setMountDash(false, nautilusDashTicks)
		}
	} else if e.Dashing && e.DashCooldown < camelDashTicks-5 {
		var wet bool
		if w := s.dimWorld(e.Dim); w != nil {
			_, _, wet = fluidOf(w.GetBlock(floorPos(e)))
		}
		if e.Grounded || e.Riding != 0 || wet {
			e.setMountDash(false, camelDashTicks)
		}
	}
	if e.DashCooldown <= 0 {
		return
	}
	e.DashCooldown--
	if e.DashCooldown != 0 {
		return
	}
	if aquatic {
		s.nautilusDashSound(e, kind, "dash_ready")
		return
	}
	id := sndCamelDashReady
	if kind == "camel_husk" {
		id = sndCamelHuskDashReady
	}
	// The camel's ready sound originates at the center of the block.
	s.playSoundSrc(e.Dim, math.Floor(e.X)+.5, math.Floor(e.Y)+.5, math.Floor(e.Z)+.5, id, srcNeutral, 1, 1, nil)
}
