package server

import (
	"iter"
	"math/bits"
)

// Each bit represents a chunk in a 16 by 16 tile. A player's 17 by 17
// natural spawn ticket touches exactly four tiles, even across zero.
// Count the whole union for the global caps, including unloaded chunks.
// Only the smaller ticking subset can become candidates this tick.
type spawnRows [16]uint16

func (rows *spawnRows) square(x, z, r int) {
	lo, hi := max(0, z-r), min(15, z+r)
	if lo > hi {
		return
	}
	mask := uint16(1<<(hi+1)-1) & (^uint16(0) << lo)
	for i := max(0, x-r); i <= min(15, x+r); i++ {
		rows[i] |= mask
	}
}

type spawnTile struct {
	x, z           int   // chunk coordinates of the first column
	members        []int // positions in the frozen player list, in input order
	covered, ready spawnRows
	total, count   int
}

func (c *spawnTickContext) indexSpawnPlayers() []*spawnTile {
	c.tiles = make(map[[2]int]*spawnTile)
	var tiles []*spawnTile
	for i, p := range c.players {
		if p.spectator && !p.tracked {
			continue
		}
		for tx := (p.cx - 8) >> 4; tx <= (p.cx+8)>>4; tx++ {
			for tz := (p.cz - 8) >> 4; tz <= (p.cz+8)>>4; tz++ {
				id := [2]int{tx, tz}
				tile := c.tiles[id]
				if tile == nil {
					tile = &spawnTile{x: tx * 16, z: tz * 16}
					c.tiles[id] = tile
					tiles = append(tiles, tile)
				}
				tile.members = append(tile.members, i)
			}
		}
	}
	return tiles
}

// Local caps always require the strict horizontal distance test. In
// particular, a spectator's ticket can contribute to the global cap,
// but can never give a local slot to a pack. A point outside a player's
// 17 by 17 square cannot be within 128 blocks of the chunk center.
func (c *spawnTickContext) localSpawnPlayers(cx, cz int) iter.Seq[int] {
	return func(yield func(int) bool) {
		tile := c.tiles[[2]int{cx >> 4, cz >> 4}]
		if tile == nil || tile.covered[cx&15]&(1<<(cz&15)) == 0 {
			return
		}
		for _, i := range tile.members {
			p := c.players[i]
			if closeForSpawning(p, cx, cz) && !yield(p.key) {
				return
			}
		}
	}
}

// Each worker owns complete tiles. No terrain generation or random
// draws are allowed here. The loaded-neighbor check only peeks at the
// provider's cache.
func (tile *spawnTile) classify(c *spawnTickContext) {
	var ticking, certain spawnRows
	for _, i := range tile.members {
		p := c.players[i]
		if !p.tracked {
			continue
		}
		x, z := p.cx-tile.x, p.cz-tile.z
		tile.covered.square(x, z, 8)
		ticking.square(x, z, min(8, c.sim))
		// The distance tracker answers true through floor(8/sqrt(2))
		// before any exact center checks, including for tracked spectators.
		certain.square(x, z, 5)
	}
	for x, row := range tile.covered {
		tile.total += bits.OnesCount16(row)
		for left := ticking[x]; left != 0; left &= left - 1 {
			z := bits.TrailingZeros16(left)
			cx, cz := tile.x+x, tile.z+z
			if !chunkSpawnReady(c.d, cx, cz) {
				continue
			}
			bit := uint16(1) << z
			close := certain[x]&bit != 0
			if !close {
				for _, i := range tile.members {
					if closeForSpawning(c.players[i], cx, cz) {
						close = true
						break
					}
				}
			}
			if close {
				tile.ready[x] |= bit
				tile.count++
			}
		}
	}
}

func (s *Server) collectSpawnCandidates(c *spawnTickContext) [][2]int {
	tiles := c.indexSpawnPlayers()
	s.simulationRanges(len(tiles), 4, func(first, last int) {
		for _, t := range tiles[first:last] {
			t.classify(c)
		}
	})
	c.chunkCount = 0
	n := 0
	for _, tile := range tiles {
		c.chunkCount += tile.total
		n += tile.count
	}
	// Merge in first-encounter tile order. Completion order must not
	// change the input to the subsequent random shuffle.
	candidates := make([][2]int, 0, n)
	for _, tile := range tiles {
		if tile.count == 0 {
			continue
		}
		for x, row := range tile.ready {
			for ; row != 0; row &= row - 1 {
				candidates = append(candidates, [2]int{tile.x + x, tile.z + bits.TrailingZeros16(row)})
			}
		}
	}
	return candidates
}
