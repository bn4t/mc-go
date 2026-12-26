package server

import "math"

// Projectile headings and locator bearings use the same angle in radians.
// With the 26.2 angle approximation, even parallel
// velocities of different lengths need not yield identical floats.
//
// Resolve the acute angle using a reference direction on a 1/256 sine
// grid. The cross product gives the sine of the small residual, where a
// cubic arcsine expansion suffices. Use one reciprocal square root
// refinement with the measured seed, preserving its small length error.
func mthAtan2(y, x float64) float64 {
	r2 := x*x + y*y
	if r2 == 0 {
		return 0
	}
	const seed = 6910469410427058090
	estimate := math.Float64frombits(seed - (math.Float64bits(r2) >> 1))
	scale := estimate * (1.5 - .5*r2*estimate*estimate)
	small, large := math.Abs(y), math.Abs(x)
	steep := small > large
	if steep {
		small, large = large, small
	}
	sine := math.RoundToEven(small*scale*256) / 256
	base := math.Asin(sine)
	residual := (small*scale)*math.Cos(base) - (large*scale)*sine
	angle := base + (6+residual*residual)*residual/6
	if steep {
		angle = math.Pi/2 - angle
	}
	if x < 0 {
		angle = math.Pi - angle
	}
	if y < 0 {
		angle = -angle
	}
	return angle
}

// Rotation uses the widened single-precision degrees per radian.
func flightAngle(y, x float64) float32 {
	return float32(mthAtan2(y, x) * 57.2957763671875)
}

func easeFlightAngle(prev, aim float32) float32 {
	// Interpolate from the equivalent previous heading nearest the aim.
	// For opposite directions use the negative turn.
	if d := aim - prev; d >= 180 || d < -180 {
		prev += 360 * float32(math.Floor((float64(d)+180)/360))
	}
	return prev + .2*(aim-prev)
}

func (e *Entity) faceFlight(dx, dy, dz float64) {
	e.Yaw = easeFlightAngle(e.Yaw, flightAngle(dx, dz))
	e.Pitch = easeFlightAngle(e.Pitch, flightAngle(dy, math.Sqrt(dx*dx+dz*dz)))
}

const flightAirDrag = float64(float32(.99))

func (e *Entity) dragFlight(drag float64) {
	e.MotionX *= drag
	e.MotionY *= drag
	e.MotionZ *= drag
}

// Thrown items accelerate before the sweep. The fluid state describes
// the end of the previous flight tick, including when summoned in water.
func (e *Entity) advanceThrow(name string) {
	if !e.NoGravity {
		switch name {
		case "splash_potion", "lingering_potion":
			e.MotionY -= .05
		case "experience_bottle":
			e.MotionY -= .07
		default:
			e.MotionY -= .03
		}
	}
	if e.arrowInWater {
		e.dragFlight(float64(float32(.8)))
	} else {
		e.dragFlight(flightAirDrag)
	}
}

// Arrows and spit sweep their original velocity. The resulting motion
// only takes effect on the next tick, with gravity applied after drag.
func (e *Entity) advanceShaft(name string) {
	drag := flightAirDrag
	if e.arrowInWater && name != "llama_spit" {
		e.FireTicks = 0
		if name != "trident" {
			drag = float64(float32(.6))
		}
	}
	e.dragFlight(drag)
	if !e.NoGravity {
		if name == "llama_spit" {
			e.MotionY -= .06
		} else {
			e.MotionY -= .05
		}
	}
}

// Rotation seeds the previous heading even when the summon has no velocity.
func (e *Entity) readFlightRotation(tag *snbtTag) {
	if tag == nil {
		return
	}
	if r := tag.vals["Rotation"]; r != nil && len(r.items) >= 2 {
		e.Yaw = float32(snbtNum(r.items[0]))
		e.Pitch = float32(snbtNum(r.items[1]))
	}
}
