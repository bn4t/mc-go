package server

import (
	"math"
	"strings"

	"mc-go/internal/world"
)

func (s *Server) recordStationaryPlayerWebContact(sess *Session, at [3]float64) {
	if (sess.fallDistance != 0 || sess.fallStart || sess.impulseImpact != nil && sess.impulseGraceTicks == 0) && s.playerTouchesWeb(sess, at, at) {
		s.recordPlayerWebContact(sess, at[1], false)
	}
}

func (s *Server) playerMoveWebContact(sess *Session, from, to [3]float64) (touches, tracked bool) {
	if sess.dead || !sess.spawned.Load() {
		return false, false
	}
	id := sess.entityID.Load()
	tracked = id != 0 && sess.travelMotion.entityID == id
	if tracked && sess.travelMotion.webSlowdown != 0 {
		s.entities.resetPlayerTravelVelocity(id)
		sess.travelMotion.webSlowdown = 0
	}
	if tracked || sess.fallDistance != 0 || sess.fallStart || to[1] < from[1] || sess.impulseImpact != nil && sess.impulseGraceTicks == 0 {
		touches = s.playerTouchesWeb(sess, from, to)
	}
	return touches, tracked
}

// playerFallResetRayHits checks for a reset at the departure pose,
// before applying the new descent and body contact.
func playerFallResetRayHits(d *dimension, from, to [3]float64) bool {
	lengthSquared := dist2(from, to)
	if lengthSquared < 1 || d == nil {
		return false
	}
	if lengthSquared > 64 {
		scale := 8 / math.Sqrt(lengthSquared)
		for axis := range from {
			to[axis] = from[axis] + (to[axis]-from[axis])*scale
		}
	}
	webShape := func(block world.Block, _ world.Pos) []cellBox {
		if !isCobweb(block) {
			return nil
		}
		return []cellBox{{0, 0, 0, 1, 1, 1}}
	}
	return !clipLevel(d, from, to, webShape, clipFluidWater).miss
}

func (s *Server) recordPlayerWebContact(sess *Session, y float64, tracked bool) {
	s.resetPlayerFallDistance(sess, y)
	if sess.impulseGraceTicks == 0 {
		sess.impulseImpact = nil
	}
	if tracked {
		sess.travelMotion.webSlowdown = float64(float32(0.05))
		if sessMobHasEff(sess, "weaving") {
			sess.travelMotion.webSlowdown = 0.25
		}
	}
}

func (s *Server) playerTouchesWeb(sess *Session, from, to [3]float64) bool {
	return s.playerMovementCrossesCells(sess, from, to, func(_ *world.World, _ world.Pos, block world.Block) float64 {
		if isCobweb(block) {
			return 1
		}
		return 0
	})
}

// playerMovementCrossesCells tests full-width cells with the given contact
// height. The endpoint is checked even when the sweep reaches its step limit.
func (s *Server) playerMovementCrossesCells(sess *Session, from, to [3]float64, cellHeight func(*world.World, world.Pos, world.Block) float64) bool {
	w := sess.world()
	half, height := s.playerCollisionDims(&sess.playerRecord)
	const inset = float64(float32(1e-5))
	lower := [3]float64{-half + inset, inset, -half + inset}
	upper := [3]float64{half - inset, height - inset, half - inset}
	if playerCellsBetween(w, to, to, lower, upper, cellHeight) {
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
			end[axis] = from[axis] + (to[axis]-from[axis])*fraction
		}
		return true
	})
	return playerCellsBetween(w, from, end, lower, upper, cellHeight)
}

func playerCellsBetween(w *world.World, from, to, lower, upper [3]float64, cellHeight func(*world.World, world.Pos, world.Block) float64) bool {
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
				if t >= 0 && t <= 1 {
					return true
				}
			}
		}
	}
	return false
}

func isCobweb(block world.Block) bool {
	name, _ := world.StateOwner(block)
	return strings.TrimPrefix(name, "minecraft:") == "cobweb"
}
