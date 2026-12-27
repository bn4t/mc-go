package server

import (
	"math"

	"mc-go/internal/world"
)

// A player steering a boat sends its own moves. For other boats, the
// server applies horizontal resistance before moving and keeps the
// vertical speed between steps.
func (s *Server) boatServerTravel(d *dimension, e *Entity) {
	if len(e.Passengers) > 0 {
		if p, ok := s.entities.GetPtr(e.Passengers[0]); ok && p.Type == EntityTypePlayer {
			e.Grounded = boatGroundedAt(d.w, e)
			return
		}
	}
	dims := entityBBDims(e)
	half := float64(float32(dims[0])) / 2
	v := s.boatForces(d, e, half, dims[1])
	s.moveServerVehicle(d, e, v, true)
}

// Ground resistance averages the blocks whose collision shape touches
// the thin slice below the hull. Accumulation is in single precision.
func (s *Server) boatDryDrag(d *dimension, e *Entity, half float64) (dragFactor float64, airborne bool) {
	var drag float32
	n := 0
	const gap = .001
	for x := int(math.Floor(e.X - half)); float64(x) < e.X+half; x++ {
		for z := int(math.Floor(e.Z - half)); float64(z) < e.Z+half; z++ {
			for y := int(math.Floor(e.Y-gap)) - 1; float64(y) < e.Y; y++ {
				pos := world.Pos{X: x, Y: y, Z: z}
				state := d.w.GetBlock(pos)
				slice := cellBox{e.X - half - float64(x), e.Y - gap - float64(y), e.Z - half - float64(z), e.X + half - float64(x), e.Y - float64(y), e.Z + half - float64(z)}
				for _, b := range s.worldCollisionShapeAt(d, state, pos) {
					if slice.intersects(b) {
						drag += float32(blockFrictionOf(state))
						n++
						break
					}
				}
			}
		}
	}
	if n == 0 {
		return float64(float32(.9)), true
	}
	return float64(drag / float32(n)), false
}

// A cart clips against blocks. A boat can also rest on a pushable
// body. Both accumulate the rounded downward travel as fall distance.
func (s *Server) moveServerVehicle(d *dimension, e *Entity, v [3]float64, boat bool) {
	dims := entityBBDims(e)
	half, h := float64(float32(dims[0]))*.5, float64(float32(dims[1]))
	b := cellBox{e.X - half, e.Y, e.Z - half, e.X + half, e.Y + h, e.Z + half}
	var bodies []aabb
	if boat && v != [3]float64{} {
		area := aabb(b)
		for i := range v {
			area[i] += min(0, v[i])
			area[i+3] += max(0, v[i])
		}
		bodies = s.boatMoveBodies(d, e, area)
	}
	shape := func(b world.Block, p world.Pos) []cellBox { return s.worldCollisionShapeAt(d, b, p) }
	_, travel := s.clipBodyTravel(d, b, v, shape, bodies)
	if travel != [3]float64{} && applyClippedTravel(v, travel) {
		e.X += travel[0]
		e.Y += travel[1]
		e.Z += travel[2]
		if !boat {
			e.PosDirty = true
			e.NeedsSync = true
		}
	}
	e.Grounded = v[1] < 0 && travel[1] != v[1]
	// A hull over water does not accumulate another step of fall
	// distance. A wet cart clears its fall on the step of entry.
	overWater := false
	if boat && travel[1] < 0 {
		k, _, _ := fluidOf(d.w.GetBlock(world.Pos{X: int(math.Floor(e.X)), Y: int(math.Floor(e.Y)) - 1, Z: int(math.Floor(e.Z))}))
		overWater = k == fluidWater
	}
	if !boat {
		_, e.cartInWater, _, _, _, _ = entityFluidScan(d.w, e.X, e.Y, e.Z, half, h, fluidWater)
	}
	if e.Grounded || e.cartInWater {
		e.FallDist = 0
	} else if travel[1] < 0 && !overWater {
		e.FallDist -= float64(float32(travel[1]))
	}
	e.MotionX, e.MotionY, e.MotionZ = v[0], v[1], v[2]
	e.HColl = travel[0] != v[0] || travel[2] != v[2]
	if travel != v {
		gravity := .04
		if e.NoGravity {
			gravity = 0
		}
		drag := 1.0
		if !boat {
			gravity = e.cartGravity()
			drag = float64(float32(.95))
		}
		s.restituteMove(e, d.w, travel[0] != v[0], travel[2] != v[2], travel[1] != v[1], e.Grounded, travel[1], v[1], gravity, drag, false)
	}
	// Both vehicles take two slime step effects, but the speed
	// multiplier on honey or soul sand applies once.
	applySlimeStep(d.w, e)
	factor := float64(float32(entitySpeedFactor(d.w, e.X, e.Y, e.Z)))
	e.MotionX *= factor
	e.MotionZ *= factor
	applySlimeStep(d.w, e)
}
