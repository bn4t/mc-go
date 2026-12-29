package server

import (
	"math"

	"mc-go/internal/world"
)

// For a shaft the server samples a particular corner of the half-block
// cube as it crosses grid lines. Use the least moving axis to select
// that corner. Ties prefer X, then Y. The other two signs determine
// which adjacent cells the same step can touch.
func shaftSampleCorner(delta [3]float64) [3]bool {
	a := 0
	for i := 1; i < 3; i++ {
		if math.Abs(delta[i]) < math.Abs(delta[a]) {
			a = i
		}
	}
	b, c := (a+1)%3, (a+2)%3
	var high [3]bool
	high[a] = delta[a] < 0
	high[b] = delta[c] < 0
	high[c] = delta[b] >= 0
	return high
}

// Visit each newly covered cell with the index of its first contact.
// The cube moves monotonically on each axis. Its preceding footprint
// suffices to exclude cells it has already visited.
func walkShaftCells(from, to [3]float64, visit func(int, world.Pos)) {
	const inset = float64(float32(.00001))
	const side = .5 - 2*inset
	delta := [3]float64{to[0] - from[0], to[1] - from[1], to[2] - from[2]}
	high := shaftSampleCorner(delta)
	var start, end, span [3]float64
	for i, x := range to {
		if i == 1 {
			x += .25
		}
		span[i] = side
		if high[i] {
			span[i] = -side
		}
		end[i] = x - span[i]/2
		start[i] = end[i] - delta[i]
	}
	var prevLo, prevHi [3]int
	lastStep := -1
	sample := func(step int, at [3]float64) {
		var lo, hi [3]int
		for i, x := range at {
			lo[i] = int(math.Floor(min(x, x+span[i])))
			hi[i] = int(math.Floor(max(x, x+span[i])))
		}
		for x := lo[0]; x <= hi[0]; x++ {
			for y := lo[1]; y <= hi[1]; y++ {
				for z := lo[2]; z <= hi[2]; z++ {
					if step != 0 && x >= prevLo[0] && x <= prevHi[0] && y >= prevLo[1] && y <= prevHi[1] && z >= prevLo[2] && z <= prevHi[2] {
						continue
					}
					lastStep = step
					visit(step, world.Pos{X: x, Y: y, Z: z})
				}
			}
		}
		prevLo, prevHi = lo, hi
	}
	sample(0, start)
	if start == end {
		return
	}
	const lastTravelStep = 15
	step := 0
	walkGridSegment(start, end, func(p world.Pos, t float64) bool {
		if t <= 0 {
			return false
		}
		if t >= 1 {
			return true
		}
		step++
		var at [3]float64
		for i, cell := range [3]int{p.X, p.Y, p.Z} {
			x := start[i] + float64(t*delta[i])
			at[i] = max(float64(cell)+inset, min(x, float64(cell+1)-inset))
		}
		sample(step, at)
		return step >= lastTravelStep
	})
	// A full sweep reaches the destination when the last permitted
	// step entered a new cell. A skipped step there misses the endpoint.
	if step < lastTravelStep || lastStep == lastTravelStep {
		sample(step+1, end)
	}
}

func (s *Server) shaftPowderAlong(e *Entity, name string, from [3]float64) {
	d := s.dimensionByName(e.Dim)
	if d == nil {
		return
	}
	last := -1
	walkShaftCells(from, [3]float64{e.X, e.Y, e.Z}, func(step int, p world.Pos) {
		if last == step || !isBlockNamed(d.w.GetBlock(p), "powder_snow") {
			return
		}
		// Commands can supply a count above the normal limit. It
		// persists until the shaft touches powder again.
		e.TicksFrozen = min(140, e.TicksFrozen)
		s.powderSnowInside(e, d, p, name)
		last = step
	})
}
