package server

import (
	"math"

	"mc-go/internal/world"
)

const (
	terrainKindOther uint8 = iota
	terrainKindAir
	terrainKindSolidCube
	terrainKindEmptyDry
	terrainKindSpecial
)

var terrainBlockKinds []uint8

func init() {
	n := world.StateCount()
	kinds := make([]uint8, n)
	for i := range n {
		b := world.Block(i)
		if b == world.Air {
			kinds[i] = terrainKindAir
			continue
		}
		name, _ := world.StateOwner(b)
		if name == "moving_piston" || name == "scaffolding" || name == "powder_snow" || isShulkerBoxBlock(b) {
			kinds[i] = terrainKindSpecial
			continue
		}
		if name == "bubble_column" || name == "nether_portal" || name == "end_portal" {
			continue
		}
		if _, _, wet := fluidOf(b); wet {
			continue
		}
		boxes := vanillaShapes[stateShapeRow(b).collision]
		if len(boxes) == 0 {
			kinds[i] = terrainKindEmptyDry
			continue
		}
		if _, hasOffset := vanillaBlockOffsets[bstate(b)]; !hasOffset && len(boxes) == 1 {
			box := boxes[0]
			if box[0] == 0 && box[1] == 0 && box[2] == 0 && box[3] == 1 && box[4] == 1 && box[5] == 1 {
				kinds[i] = terrainKindSolidCube
			}
		}
	}
	terrainBlockKinds = kinds
}

func terrainBlockKind(b world.Block) uint8 {
	if int(b) >= 0 && int(b) < len(terrainBlockKinds) {
		return terrainBlockKinds[b]
	}
	return terrainKindOther
}

// A player may test several poses and request several movements near
// the same set of cells. This cache can prove an empty box. It never
// rejects a move or answers the separate live entity collision test.
// Any overlap, moving shape or missing data takes the ordinary path.
type playerTerrain struct {
	stamp      world.ColumnStamp
	center     world.Pos
	count      int // negative if this neighborhood requires live checks
	obstacles  [8]aabb
	dry        bool
	portalFree bool
	floorBits  uint32
	airBits    uint32 // columns with four air cells starting at center.Y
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

func (c *playerTerrain) scanColumn(w *world.World, px, pz, centerY int, bit uint, n *int, column *[5]world.Block) bool {
	p := world.Pos{X: px, Y: centerY - 1, Z: pz}
	w.ReadColumn(p, column[:])
	bitMask := uint32(1) << bit
	for i, b := range column {
		switch terrainBlockKind(b) {
		case terrainKindAir:
			continue
		case terrainKindSolidCube:
			if i == 0 {
				c.floorBits |= bitMask
				continue
			}
			c.airBits &^= bitMask
			if *n == len(c.obstacles) {
				return false
			}
			py := float64(centerY - 1 + i)
			c.obstacles[*n] = aabb{float64(px), py, float64(pz), float64(px + 1), py + 1, float64(pz + 1)}
			*n++
			continue
		case terrainKindEmptyDry:
			if i > 0 {
				c.airBits &^= bitMask
			}
			continue
		case terrainKindSpecial:
			return false
		}
		name, _ := world.StateOwner(b)
		if name == "moving_piston" || name == "scaffolding" || name == "powder_snow" || isShulkerBoxBlock(b) {
			return false
		}
		if name == "nether_portal" || name == "end_portal" {
			c.portalFree = false
		}
		if i > 0 {
			c.airBits &^= bitMask
		}
		if i > 0 && c.dry {
			_, _, wet := fluidOf(b)
			c.dry = !wet && name != "bubble_column"
		}
		p.Y = centerY - 1 + i
		for _, box := range measuredCollisionShapeAt(b, p) {
			if i == 0 && box[0] <= 0 && box[2] <= 0 && box[3] >= 1 && box[5] >= 1 && box[1] < 1 && box[4] == 1 {
				c.floorBits |= bitMask
			}
			top := float64(p.Y) + box[4]
			if top <= float64(centerY) {
				continue
			}
			if *n == len(c.obstacles) {
				return false
			}
			c.obstacles[*n] = aabb{float64(px) + box[0], float64(p.Y) + box[1], float64(pz) + box[2], float64(px) + box[3], top, float64(pz) + box[5]}
			*n++
		}
	}
	return true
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
	lowX, lowZ := center.X-2, center.Z-2
	highX, highZ := center.X+2, center.Z+2
	// Never generate an extra chunk for speculation. If a base is
	// missing, wait for normal preparation before trying this row again.
	if w.Provided() {
		for cx := lowX >> 4; cx <= highX>>4; cx++ {
			for cz := lowZ >> 4; cz <= highZ>>4; cz++ {
				if w.PeekBaseChunk(cx, cz) == nil {
					c.center, c.count = center, -1
					c.dry, c.portalFree, c.floorBits, c.airBits = true, false, 0, allPlayerAir
					c.stamp = world.ColumnStamp{}
					return
				}
			}
		}
	}
	newStamp := w.StampColumns(lowX, lowZ, highX, highZ)
	dx, dz := center.X-c.center.X, center.Z-c.center.Z
	if c.count == 0 && c.dry && c.portalFree && c.center.Y == center.Y &&
		dx >= -1 && dx <= 1 && dz >= -1 && dz <= 1 && c.stamp.Current(w) {
		oldFloor, oldAir := c.floorBits, c.airBits
		var nextFloor, nextAir uint32
		for nx := range 5 {
			ox := nx + dx
			for nz := range 5 {
				oz := nz + dz
				newBit := uint(5*nx + nz)
				if ox >= 0 && ox < 5 && oz >= 0 && oz < 5 {
					oldBit := uint(5*ox + oz)
					if oldFloor&(1<<oldBit) != 0 {
						nextFloor |= 1 << newBit
					}
					if oldAir&(1<<oldBit) != 0 {
						nextAir |= 1 << newBit
					}
				} else {
					nextAir |= 1 << newBit
				}
			}
		}
		c.center, c.count = center, -1
		c.dry, c.portalFree, c.floorBits, c.airBits = true, true, nextFloor, nextAir
		c.stamp = newStamp
		n := 0
		var column [5]world.Block
		for nx := range 5 {
			ox := nx + dx
			for nz := range 5 {
				oz := nz + dz
				if ox >= 0 && ox < 5 && oz >= 0 && oz < 5 {
					continue
				}
				if !c.scanColumn(w, lowX+nx, lowZ+nz, center.Y, uint(5*nx+nz), &n, &column) {
					return
				}
			}
		}
		c.count = n
		return
	}
	c.center, c.count = center, -1
	c.dry, c.portalFree, c.floorBits, c.airBits = true, true, 0, allPlayerAir
	c.stamp = newStamp
	n := 0
	var column [5]world.Block
	for px := lowX; px <= highX; px++ {
		for pz := lowZ; pz <= highZ; pz++ {
			if !c.scanColumn(w, px, pz, center.Y, uint(5*(px-lowX)+pz-lowZ), &n, &column) {
				return
			}
		}
	}
	c.count = n
}

const allPlayerAir = 1<<25 - 1

// airColumnPair reports whether both cells (bx, fy, bz) and (bx, ey, bz)
// are proven to be world.Air by the prepared terrain snapshot.
func (c *playerTerrain) airColumnPair(w *world.World, bx, fy, ey, bz int) bool {
	if c.airBits == 0 || c.count < 0 {
		return false
	}
	p := c.center
	if fy < p.Y || fy >= p.Y+4 || ey < p.Y || ey >= p.Y+4 {
		return false
	}
	ix, iz := bx-(p.X-2), bz-(p.Z-2)
	if uint(ix) >= 5 || uint(iz) >= 5 {
		return false
	}
	if c.airBits&(1<<uint(5*ix+iz)) == 0 {
		return false
	}
	return c.stamp.Current(w)
}

// portalFreeAt reports whether the prepared neighborhood proves that neither
// an end_portal at the feet cell nor a nether_portal touching the player's box
// exists around (x, y, z).
func (c *playerTerrain) portalFreeAt(w *world.World, x, y, z, half, height float64) bool {
	if !c.portalFree || c.count < 0 || !(half > 0 && height > 0) {
		return false
	}
	p := c.center
	return y >= float64(p.Y) && y+height < float64(p.Y+4) &&
		x-half >= float64(p.X-2) && x+half < float64(p.X+3) &&
		z-half >= float64(p.Z-2) && z+half < float64(p.Z+3) &&
		c.stamp.Current(w)
}

// The full swept box contains both the straight contact scan and
// every axis-ordered portal segment. Include the upper face because
// fire and cauldron tests round both endpoints down without an inset.
// A dry or passable cell alone does not prove the absence of effects.
func (c *playerTerrain) airSweep(w *world.World, from, to [3]float64, half, height float64) bool {
	if c.airBits == 0 || c.count < 0 {
		return false
	}
	x0, x1 := min(from[0], to[0])-half, max(from[0], to[0])+half
	z0, z1 := min(from[2], to[2])-half, max(from[2], to[2])+half
	lowX, lowZ := c.center.X-2, c.center.Z-2
	y := float64(c.center.Y)
	if !(half > 0 && height > 0 && min(from[1], to[1]) >= y && max(from[1], to[1])+height < y+4 &&
		x0 >= float64(lowX) && x1 < float64(lowX+5) && z0 >= float64(lowZ) && z1 < float64(lowZ+5)) {
		return false
	}
	if c.airBits != allPlayerAir {
		start, end := int(math.Floor(z0))-lowZ, int(math.Floor(z1))-lowZ
		mask := uint32(1<<(end+1)-1) & (^uint32(0) << start)
		for x := int(math.Floor(x0)); x <= int(math.Floor(x1)); x++ {
			if c.airBits>>(5*(x-lowX))&mask != mask {
				return false
			}
		}
	}
	return c.stamp.Current(w)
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
