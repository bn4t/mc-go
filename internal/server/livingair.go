package server

import (
	"math"

	"mc-go/internal/world"
)

// Air motion uses the same promoted float constants for players and mobs.
const (
	livingVerticalDrag      = float64(float32(0.98))
	livingAirHorizontalDrag = float64(float32(0.91))
)

type livingVerticalForces struct {
	gravity, levitationTarget, drag float64
	slowFalling                     bool
}

func (forces livingVerticalForces) effectiveGravity(vy float64) float64 {
	if forces.slowFalling && vy <= 0 {
		return min(forces.gravity, 0.01)
	}
	return forces.gravity
}

func (forces livingVerticalForces) airMotion(vy float64) float64 {
	if forces.levitationTarget > 0 {
		return (vy + float64((forces.levitationTarget-vy)*0.2)) * forces.drag
	}
	return (vy - forces.effectiveGravity(vy)) * forces.drag
}

func livingAirDrag(retention, modifier float32) float32 {
	loss := float32((1 - retention) * modifier)
	return max(0, 1-loss)
}

func clearSmallComponent(v float64) float64 {
	if math.Abs(v) < 0.003 {
		return 0
	}
	return v
}

// Players compare horizontal speed as a vector. Mobs apply the
// threshold separately to each component, including diagonal motion.
func clearSmallPlayerVelocity(motion [3]float64) [3]float64 {
	if float64(motion[0]*motion[0])+float64(motion[2]*motion[2]) < 9e-6 {
		motion[0], motion[2] = 0, 0
	}
	motion[1] = clearSmallComponent(motion[1])
	return motion
}

// mobAirTravel integrates the current velocity, then prepares the next
// frame's velocity. Friction uses the surface at the start of the frame.
// The ground flag and fall impact come from this frame's downward collision.
func (s *Server) mobAirTravel(e *Entity, w *world.World, name string, bounds [2]float64, friction float64) {
	attr := func(key string, def float64) float64 {
		return sanitizeAttributeValue(key, s.mobAttr(e, name, key, def))
	}
	modifier := float32(attr("air_drag_modifier", 1))
	horizontal := livingAirDrag(float32(livingAirHorizontalDrag), modifier)
	if e.Grounded {
		horizontal *= min(1, livingAirDrag(float32(friction), float32(attr("friction_modifier", 1))))
	}
	forces := livingVerticalForces{
		drag:        float64(livingAirDrag(float32(livingVerticalDrag), modifier)),
		slowFalling: mobHasLiveEffect(e, effectSlowFalling, s.clock.count),
	}
	if !e.NoGravity {
		forces.gravity = attr("gravity", .08)
	}
	if mobHasLiveEffect(e, effectLevitation, s.clock.count) {
		forces.levitationTarget = .05 * (float64(e.Effects[effectLevitation].amplifier) + 1)
	}
	if forces.slowFalling || forces.levitationTarget > 0 {
		e.FallDist = 0
	}
	previousY, beforeDescent := e.Y, e.FallDist
	dy := e.MotionY
	half, height := float64(float32(bounds[0]))/2, float64(float32(bounds[1]))
	e.Grounded = s.entityMove(e, w, half, height, e.MotionX, dy, e.MotionZ, forces.effectiveGravity(dy), livingVerticalDrag, true)
	if dy < 0 {
		// The distance counter is a double, but each downward increment
		// rounds to float precision before it reaches the accumulator.
		if e.Grounded {
			dy = e.Y - previousY
		}
		e.FallDist += float64(float32(-dy))
	}
	if e.Grounded {
		s.mobGroundContact(e, half, beforeDescent)
	}
	e.MotionY = forces.airMotion(e.MotionY)
	if !e.Grounded && e.MotionY < 0 && name == "chicken" {
		e.MotionY *= .6
	}
	e.MotionX *= float64(horizontal)
	e.MotionZ *= float64(horizontal)
}

// Dust uses the pre-impact distance, including the safe-distance modifier
// but independent of damage immunity, block cushioning and damage scaling.
func mobLandingDustCount(distance, safe float64) int32 {
	power := math.Floor(distance + 1e-6 - safe)
	if !(power > 0) {
		return 0
	}
	return int32(min(375, 30+float64(10*power)))
}

// On a neighboring support, project the body's center onto that block's
// edge. The vertical coordinate remains the actual landing height.
func mobLandingDustPosition(e *Entity, support world.Pos) [3]float64 {
	if int(math.Floor(e.X)) == support.X && int(math.Floor(e.Z)) == support.Z {
		return [3]float64{e.X, e.Y, e.Z}
	}
	x, z := float64(support.X)+.5, float64(support.Z)+.5
	dx, dz := e.X-x, e.Z-z
	size := max(math.Abs(dx), math.Abs(dz))
	return [3]float64{x + .5*dx/size, e.Y, z + .5*dz/size}
}

func (s *Server) mobGroundContact(e *Entity, half, beforeDescent float64) {
	d := s.dims[e.Dim]
	foot := world.Pos{X: int(math.Floor(e.X)), Y: int(math.Floor(e.Y - float64(float32(.2)))), Z: int(math.Floor(e.Z))}
	if e.FallDist > 0 {
		context := playerShapeContext{fallDistance: e.FallDist}
		if support, ok := s.findFootSupportAt(d, e.X, e.Y, e.Z, half, context, true); ok {
			foot = support
		}
		s.mobFallDamage(e, d, foot, beforeDescent)
	}
	e.FallDist = 0
	if name, _ := blockNameAt(d, foot); name == "turtle_egg" {
		s.turtleEggStepOn(d, foot, e)
	}
}
