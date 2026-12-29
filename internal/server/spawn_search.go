package server

import (
	"cmp"
	"math"
	"math/bits"
	"slices"
)

// An unbounded nearest-player query cannot use the set of players
// inside the local cap radius. Partition positions only, keeping the
// keys and order of the cap table intact. Queries need a distance and
// never use the identity of a tied player.
type spawnSearch []spawnBox

type spawnBox struct {
	low, high [3]float64
	points    [][3]float64 // leaves only
}

const spawnLeafSize = 16

func buildSpawnSearch(players []spawnPlayer) spawnSearch {
	if len(players) < 2*spawnLeafSize {
		return nil
	}
	points := make([][3]float64, 0, len(players))
	for _, p := range players {
		// A nonfinite position cannot improve a finite distance.
		if p.spectator || !(math.Abs(p.x) <= math.MaxFloat64 && math.Abs(p.y) <= math.MaxFloat64 && math.Abs(p.z) <= math.MaxFloat64) {
			continue
		}
		points = append(points, [3]float64{p.x, p.y, p.z})
	}
	// A binary heap with its root at 1. Median splits keep the last
	// level within the next power of two of the required leaf count.
	depth := bits.Len(uint((max(1, len(points)) - 1) / spawnLeafSize))
	boxes := make(spawnSearch, 2<<depth)
	boxes.split(1, points)
	return boxes
}

func (boxes spawnSearch) split(id int, points [][3]float64) {
	box := &boxes[id]
	if len(points) == 0 {
		box.points = points
		return
	}
	box.low, box.high = points[0], points[0]
	for _, p := range points[1:] {
		for i := range 3 {
			box.low[i] = min(box.low[i], p[i])
			box.high[i] = max(box.high[i], p[i])
		}
	}
	if len(points) <= spawnLeafSize {
		box.points = points
		return
	}
	axis := 0
	for i := 1; i < 3; i++ {
		if box.high[i]-box.low[i] > box.high[axis]-box.low[axis] {
			axis = i
		}
	}
	if box.high[axis] == box.low[axis] {
		box.points = points[:1]
		return
	}
	slices.SortFunc(points, func(a, b [3]float64) int { return cmp.Compare(a[axis], b[axis]) })
	mid := len(points) / 2
	boxes.split(id*2, points[:mid])
	boxes.split(id*2+1, points[mid:])
}

// This lower bound includes the vertical axis, even for players far
// above an underground pack. Use the same sum order as the leaf test.
func (b *spawnBox) bound(q [3]float64) float64 {
	var d [3]float64
	for i := range 3 {
		if q[i] < b.low[i] {
			d[i] = b.low[i] - q[i]
		} else if q[i] > b.high[i] {
			d[i] = q[i] - b.high[i]
		}
	}
	return float64(d[0]*d[0]) + float64(d[1]*d[1]) + float64(d[2]*d[2])
}

func (boxes spawnSearch) nearest(id int, q [3]float64, best float64) float64 {
	if pts := boxes[id].points; pts != nil {
		for _, p := range pts {
			dx, dy, dz := p[0]-q[0], p[1]-q[1], p[2]-q[2]
			if d := float64(dx*dx) + float64(dy*dy) + float64(dz*dz); d < best {
				best = d
			}
		}
		return best
	}
	left, right := id*2, id*2+1
	a, b := boxes[left].bound(q), boxes[right].bound(q)
	if b < a {
		a, b, left, right = b, a, right, left
	}
	if a < best {
		best = boxes.nearest(left, q, best)
		if b < best {
			best = boxes.nearest(right, q, best)
		}
	}
	return best
}
