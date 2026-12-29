package server

import (
	"math"

	"mc-go/internal/world"
)

// The hull samples the highest water level over its footprint.
// The water height and the sum with the block Y both round to float.
func boatWaterLevel(w *world.World, e *Entity, half float64, y int) (float64, bool) {
	var h float32
	var flowing bool
	for x := int(math.Floor(e.X - half)); float64(x) < e.X+half; x++ {
		for z := int(math.Floor(e.Z - half)); float64(z) < e.Z+half; z++ {
			k, lv, ok := fluidOf(w.GetBlock(world.Pos{X: x, Y: y, Z: z}))
			if !ok || k != fluidWater {
				continue
			}
			level := float32(fluidTopHeight(w, x, y, z, k, lv))
			if level > h {
				h = level
				flowing = lv != 0
			} else if h == level && lv != 0 {
				flowing = true
			}
		}
	}
	return float64(float32(y) + h), flowing
}

// Submersion in a source and submersion in flowing water give
// the hull different vertical accelerations. With part of the hull
// above water the submerged fraction determines its lift.
func (s *Server) boatForces(d *dimension, e *Entity, half, height float64) [3]float64 {
	const air = float64(float32(.9))
	top := e.Y + height
	water, _ := boatWaterLevel(d.w, e, half, int(math.Floor(e.Y)))
	upper, flow := boatWaterLevel(d.w, e, half, int(math.Floor(top)))
	under := upper > top+.001
	drag, dy := air, e.MotionY
	if !e.NoGravity {
		dy -= .04
	}
	if !under && water <= e.Y {
		drag, e.boatWasAir = s.boatDryDrag(d, e, half)
	} else {
		e.FallDist = 0
		if e.boatWasAir {
			// Crossing from air sets the water line once. The horizontal
			// velocity is unchanged on this step.
			e.boatWasAir = false
			level := upper
			for y := int(math.Floor(top)); float64(y) < top-e.MotionY; y++ {
				level, _ = boatWaterLevel(d.w, e, half, y)
				if level < float64(y+1) {
					break
				}
			}
			y := level - height + .101
			hull := cellBox{e.X - half, y, e.Z - half, e.X + half, y + height, e.Z + half}
			if !s.intersectsWorldCollision(d, hull) {
				e.Y = y
				return [3]float64{e.MotionX, 0, e.MotionZ}
			}
		}
		lift := (water - e.Y) / height
		if under {
			if flow {
				dy = e.MotionY - .0007
				lift = 0
			} else {
				drag = float64(float32(.45))
				lift = float64(float32(.01))
			}
		}
		if lift > 0 {
			// Both operands are rounded to double before division.
			gravity := .04
			dy = (dy + float64(lift*(gravity/.65))) * .75
		}
	}
	return [3]float64{e.MotionX * drag, dy, e.MotionZ * drag}
}

func (e *Entity) cartGravity() float64 {
	if e.NoGravity {
		return 0
	}
	if e.cartInWater {
		return .005
	}
	return .04
}
