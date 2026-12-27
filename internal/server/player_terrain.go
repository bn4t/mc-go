package server

import (
	"math"

	"mc-go/internal/world"
)

// A player may test several poses and request several movements near
// the same set of cells. This cache can prove an empty box. It never
// rejects a move or answers the separate live entity collision test.
// Any overlap, moving shape or missing data takes the ordinary path.
type playerTerrain struct {
	stamp     world.ColumnStamp
	center    world.Pos
	count     int // negative if this neighborhood requires live checks
	obstacles [8]aabb
	dry       bool
	floorBits uint32
}

// Static collision reads are independent. No worker commits movement,
// advances a player, changes tracking or calls a plugin. The owner
// joins these reads before the ordered per-player effects begin.
func (s *Server) preparePlayerTerrain(players []*Session) {
	if len(players) < 16 {
		return
	}
	s.simulationRanges(len(players), 16, func(first, last int) {
		for _, q := range players[first:last] {
			if !q.gameplayTickReady() || !q.spawned.Load() || q.dead {
				continue
			}
			x, y, z, _, _, _ := q.Pos()
			q.terrain.prepare(q.world(), x, y, z)
		}
	})
}

func (c *playerTerrain) prepare(w *world.World, x, y, z float64) {
	if !(math.Abs(x) <= 32e6 && math.Abs(y) <= 32e6 && math.Abs(z) <= 32e6) {
		c.stamp = world.ColumnStamp{}
		return
	}
	center := world.Pos{X: int(math.Floor(x)), Y: int(math.Floor(y)), Z: int(math.Floor(z))}
	if c.center == center && c.stamp.Current(w) {
		return
	}
	c.center, c.count = center, -1
	c.dry, c.floorBits = true, 0
	lowX, lowZ := center.X-2, center.Z-2
	highX, highZ := center.X+2, center.Z+2
	// Never generate an extra chunk for speculation. If a base is
	// missing, wait for normal preparation before trying this row again.
	if w.Provided() {
		for cx := lowX >> 4; cx <= highX>>4; cx++ {
			for cz := lowZ >> 4; cz <= highZ>>4; cz++ {
				if w.PeekBaseChunk(cx, cz) == nil {
					c.stamp = world.ColumnStamp{}
					return
				}
			}
		}
	}
	c.stamp = w.StampColumns(lowX, lowZ, highX, highZ)
	n := 0
	var column [5]world.Block
	for px := lowX; px <= highX; px++ {
		for pz := lowZ; pz <= highZ; pz++ {
			p := world.Pos{X: px, Y: center.Y - 1, Z: pz}
			w.ReadColumn(p, column[:])
			for i, b := range column {
				if b == world.Air {
					continue
				}
				name, _ := world.StateOwner(b)
				if name == "moving_piston" || name == "scaffolding" || name == "powder_snow" || isShulkerBoxBlock(b) {
					return
				}
				if i > 0 && c.dry {
					_, _, wet := fluidOf(b)
					c.dry = !wet && name != "bubble_column"
				}
				p.Y = center.Y - 1 + i
				for _, box := range measuredCollisionShapeAt(b, p) {
					if i == 0 && box[0] <= 0 && box[2] <= 0 && box[3] >= 1 && box[5] >= 1 && box[1] < 1 && box[4] == 1 {
						c.floorBits |= 1 << (5*(px-lowX) + pz - lowZ)
					}
					top := float64(p.Y) + box[4]
					if top <= float64(center.Y) {
						continue
					}
					if n == len(c.obstacles) {
						return
					}
					c.obstacles[n] = aabb{float64(px) + box[0], float64(p.Y) + box[1], float64(pz) + box[2], float64(px) + box[3], top, float64(pz) + box[5]}
					n++
				}
			}
		}
	}
	c.count = n
}

// Dry layers start at the prepared foot level. The layer below can
// contain waterlogged ground. A lower foot position must consult the
// live fluid path even when it misses every solid obstacle.
func (c *playerTerrain) fluidFree(w *world.World, box cellBox) bool {
	if !c.dry || c.count < 0 {
		return false
	}
	p := c.center
	return box[0] >= float64(p.X-2) && box[1] >= float64(p.Y) && box[2] >= float64(p.Z-2) &&
		box[3] <= float64(p.X+3) && box[4] <= float64(p.Y+4) && box[5] <= float64(p.Z+3) && c.stamp.Current(w)
}

// A static box covering a full square at this exact Y must intersect
// any ordinary foot box centered on it. A miss says nothing about a
// partial surface, a neighbor or a taller shape one layer down.
func (c *playerTerrain) support(w *world.World, x, y, z, half float64) (world.Pos, bool) {
	p := c.center
	if c.floorBits == 0 || c.count < 0 || y != float64(p.Y) || !(half > 2e-5 && half <= 1 && x >= float64(p.X-1) && x < float64(p.X+2) && z >= float64(p.Z-1) && z < float64(p.Z+2)) {
		return world.Pos{}, false
	}
	px, pz := int(math.Floor(x)), int(math.Floor(z))
	bit := 5*(px-p.X+2) + pz - p.Z + 2
	if c.floorBits&(1<<bit) == 0 || !c.stamp.Current(w) {
		return world.Pos{}, false
	}
	return world.Pos{X: px, Y: p.Y - 1, Z: pz}, true
}

func (c *playerTerrain) clear(w *world.World, box aabb) bool {
	if c.count < 0 || !c.stamp.Current(w) {
		return false
	}
	// One surrounding cell on every face is included in the original
	// scan. A strict upper bound also covers floor(max) at integer edges.
	p := c.center
	if !(box[0] >= float64(p.X-1) && box[1] >= float64(p.Y) && box[2] >= float64(p.Z-1) &&
		box[3] < float64(p.X+2) && box[4] < float64(p.Y+3) && box[5] < float64(p.Z+2)) {
		return false
	}
	for _, shape := range c.obstacles[:c.count] {
		if box.intersects(shape) {
			return false
		}
	}
	return true
}
