package server

import (
	"math"

	"mc-go/internal/world"
)

type playerStuckContact struct {
	web, berry, thornyBerry, powder, honey bool
}

func berryBushCanHurt(movement [3]float64) bool {
	const threshold = float64(float32(0.003))
	return math.Abs(movement[0]) >= threshold || math.Abs(movement[2]) >= threshold
}

func playerHasFallToReset(sess *Session) bool {
	return sess.fallDistance != 0 || sess.fallStart || sess.impulseImpact != nil && sess.impulseGraceTicks == 0
}

func (s *Server) recordStationaryPlayerStuckContact(sess *Session, at [3]float64) {
	if playerHasFallToReset(sess) || berryBushCanHurt(sess.lastDelta) {
		contact := s.playerStuckBlocks(sess, at, at)
		s.recordPlayerStuckContact(sess, contact, at[1], false, sess.lastDelta)
	}
}

func (s *Server) playerMoveStuckContact(sess *Session, from, to, movement [3]float64) (contact playerStuckContact, tracked bool) {
	return s.playerMoveStuckContactWithAir(sess, from, to, movement, false)
}

func (s *Server) playerMoveStuckContactWithAir(sess *Session, from, to, movement [3]float64, airProven bool) (contact playerStuckContact, tracked bool) {
	if sess.dead || !sess.spawned.Load() {
		return contact, false
	}
	id := sess.entityID.Load()
	tracked = id != 0 && sess.travelMotion.entityID == id
	if tracked && sess.travelMotion.stuckSlowdown != 0 {
		s.entities.resetPlayerTravelVelocity(id)
		sess.travelMotion.stuckSlowdown = 0
	}
	if !airProven && (tracked || playerHasFallToReset(sess) || movement[1] < 0 || berryBushCanHurt(movement)) {
		contact = s.playerStuckBlocks(sess, from, to)
		contact.powder = playerFeetInPowder(sess, to[0], to[1], to[2])
	}
	return contact, tracked
}

func (s *Server) recordPlayerStuckContact(sess *Session, contact playerStuckContact, y float64, tracked bool, movement [3]float64) {
	if !contact.web && !contact.berry && !contact.powder {
		return
	}
	s.resetPlayerFallDistance(sess, y)
	if sess.impulseGraceTicks == 0 {
		sess.impulseImpact = nil
	}
	if tracked {
		switch {
		case contact.web:
			sess.travelMotion.stuckSlowdown = float64(float32(0.05))
			if sessMobHasEff(sess, "weaving") {
				sess.travelMotion.stuckSlowdown = 0.25
			}
		case contact.berry:
			sess.travelMotion.stuckSlowdown = 0.75
		case contact.powder:
			sess.travelMotion.stuckSlowdown = 1.5
		}
	}
	if contact.thornyBerry && berryBushCanHurt(movement) {
		s.damageWith(sess, 1, translatable("death.attack.sweetBerryBush", playerChatComponent(sess)),
			damageSource{typeName: "sweet_berry_bush"})
	}
}

func (s *Server) playerStuckBlocks(sess *Session, from, to [3]float64) playerStuckContact {
	var contact playerStuckContact
	spectator := sess.mode() == GameModeSpectator
	height := func(_ *world.World, pos world.Pos, block world.Block) float64 {
		name, _ := world.StateOwner(block)
		if name == "cobweb" || name == "sweet_berry_bush" && !spectator {
			return 1
		}
		if name == "honey_block" && !spectator && to[1] <= float64(pos.Y)+0.9375-1e-7 {
			half, _ := s.playerCollisionDims(&sess.playerRecord)
			side := 0.4375 + half
			if math.Abs(float64(pos.X)+0.5-to[0])+1e-7 > side ||
				math.Abs(float64(pos.Z)+0.5-to[2])+1e-7 > side {
				return 1
			}
		}
		return 0
	}
	s.visitPlayerMovementCells(sess, from, to, height, func(_ world.Pos, block world.Block) bool {
		name, _ := world.StateOwner(block)
		switch name {
		case "cobweb":
			contact.web = true
		case "honey_block":
			contact.honey = true
		case "sweet_berry_bush":
			contact.berry = true
			age, hasAge := world.StateProperty(block, "age")
			contact.thornyBerry = contact.thornyBerry || hasAge && age != "0"
		}
		return contact.web && contact.thornyBerry && contact.honey
	})
	return contact
}

func (s *Server) applyPlayerHoneySlide(sess *Session, y float64) {
	if !sess.dead && s.entities.slidePlayerOnHoney(sess.entityID.Load()) {
		s.resetPlayerFallDistance(sess, y)
		s.fireHoneySlide(sess)
	}
}

// visitPlayerMovementCells tests full-width cells with the given contact
// height. The endpoint is checked even when the sweep reaches its step limit.
// The visitor returns true to stop at a contact.
func (s *Server) visitPlayerMovementCells(sess *Session, from, to [3]float64, cellHeight func(*world.World, world.Pos, world.Block) float64, visit func(world.Pos, world.Block) bool) bool {
	w := sess.world()
	half, height := s.playerCollisionDims(&sess.playerRecord)
	if sess.terrain.airSweep(w, from, to, half, height) {
		return false
	}
	const inset = float64(float32(1e-5))
	lower := [3]float64{-half + inset, inset, -half + inset}
	upper := [3]float64{half - inset, height - inset, half - inset}
	if playerCellsBetween(w, to, to, lower, upper, cellHeight, visit) {
		return true
	}
	if from == to {
		return false
	}

	// Every new occupied cell has to be crossed by a leading face of
	// the box. Trace the leading corner to bound the travel scan.
	var leadingStart, leadingEnd [3]float64
	for axis := range from {
		offset := upper[axis]
		if to[axis] < from[axis] {
			offset = lower[axis]
		}
		leadingStart[axis] = from[axis] + offset
		leadingEnd[axis] = to[axis] + offset
	}
	const maxTravelSteps = 16
	steps := 0
	end := to
	walkBlockSegment(leadingStart, leadingEnd, func(_ world.Pos, fraction float64) bool {
		if steps < maxTravelSteps {
			steps++
			return false
		}
		for axis := range from {
			end[axis] = from[axis] + float64((to[axis]-from[axis])*fraction)
		}
		return true
	})
	return playerCellsBetween(w, from, end, lower, upper, cellHeight, visit)
}

func playerCellsBetween(w *world.World, from, to, lower, upper [3]float64, cellHeight func(*world.World, world.Pos, world.Block) float64, visit func(world.Pos, world.Block) bool) bool {
	var minCell, maxCell [3]int
	for axis := range from {
		minCell[axis] = int(math.Floor(math.Min(from[axis], to[axis]) + lower[axis]))
		maxCell[axis] = int(math.Floor(math.Max(from[axis], to[axis]) + upper[axis]))
	}
	dx, dy, dz := to[0]-from[0], to[1]-from[1], to[2]-from[2]
	for x := minCell[0]; x <= maxCell[0]; x++ {
		for y := minCell[1]; y <= maxCell[1]; y++ {
			for z := minCell[2]; z <= maxCell[2]; z++ {
				pos := world.Pos{X: x, Y: y, Z: z}
				block := w.GetBlock(pos)
				if block == world.Air {
					continue
				}
				height := cellHeight(w, pos, block)
				if height <= 0 {
					continue
				}
				// Expanding the cell by the player's box lets a ray test
				// the moving body without picking up diagonal near misses.
				t := rayAABB(from[0], from[1], from[2], dx, dy, dz,
					float64(x)-upper[0], float64(y)-upper[1], float64(z)-upper[2],
					float64(x+1)-lower[0], float64(y)+height-lower[1], float64(z+1)-lower[2])
				if t >= 0 && t <= 1 && visit(pos, block) {
					return true
				}
			}
		}
	}
	return false
}
