package server

import (
	"sort"

	"mc-go/internal/world"
)

// blockLightSection is one section's stored block light (nibble-packed in wire
// YZX order: even index in low nibble, odd index in high nibble) and how many
// of its cells are non-zero.
type blockLightSection struct {
	cells [2048]byte
	lit   int
}

// blockLightGrid is a dimension's block-light storage: per-chunk,
// per-section (absolute section y) nibble arrays, so a generated world's
// lava and lichen light stays a few compact arrays per chunk instead of a map
// entry per lit cell.
type blockLightGrid struct {
	secs map[[2]int]map[int]*blockLightSection
	n    int
}

func blockLightIndex(p world.Pos) int { return (p.Y&15)<<8 | (p.Z&15)<<4 | p.X&15 }

func (g *blockLightGrid) section(p world.Pos, create bool) *blockLightSection {
	ck := [2]int{p.X >> 4, p.Z >> 4}
	col := g.secs[ck]
	if col == nil {
		if !create {
			return nil
		}
		if g.secs == nil {
			g.secs = map[[2]int]map[int]*blockLightSection{}
		}
		col = map[int]*blockLightSection{}
		g.secs[ck] = col
	}
	s := col[p.Y>>4]
	if s == nil && create {
		s = &blockLightSection{}
		col[p.Y>>4] = s
	}
	return s
}

// get returns the stored block light at p.
func (g *blockLightGrid) get(p world.Pos) uint8 {
	if g.n == 0 {
		return 0
	}
	if s := g.section(p, false); s != nil {
		i := blockLightIndex(p)
		b := s.cells[i>>1]
		if i&1 == 0 {
			return b & 0x0f
		}
		return b >> 4
	}
	return 0
}

// set stores v (non-zero, 0..15) at p.
func (g *blockLightGrid) set(p world.Pos, v uint8) {
	v &= 0x0f
	if v == 0 {
		g.del(p)
		return
	}
	s := g.section(p, true)
	i := blockLightIndex(p)
	b := s.cells[i>>1]
	if i&1 == 0 {
		if b&0x0f == 0 {
			s.lit++
			g.n++
		}
		s.cells[i>>1] = (b & 0xf0) | v
	} else {
		if b>>4 == 0 {
			s.lit++
			g.n++
		}
		s.cells[i>>1] = (b & 0x0f) | (v << 4)
	}
}

// del zeroes p, reporting whether it was lit.
func (g *blockLightGrid) del(p world.Pos) bool {
	if g.n == 0 {
		return false
	}
	s := g.section(p, false)
	if s == nil {
		return false
	}
	i := blockLightIndex(p)
	b := s.cells[i>>1]
	if i&1 == 0 {
		if b&0x0f == 0 {
			return false
		}
		s.cells[i>>1] = b & 0xf0
	} else {
		if b>>4 == 0 {
			return false
		}
		s.cells[i>>1] = b & 0x0f
	}
	s.lit--
	g.n--
	if s.lit == 0 {
		ck := [2]int{p.X >> 4, p.Z >> 4}
		col := g.secs[ck]
		delete(col, p.Y>>4)
		if len(col) == 0 {
			delete(g.secs, ck)
		}
	}
	return true
}

// len is the number of lit cells.
func (g *blockLightGrid) len() int { return g.n }

// copySection copies a lit section's wire-order nibbles into dst.
func (g *blockLightGrid) copySection(cx, cz, secY int, dst *[2048]byte) bool {
	if g.n == 0 {
		return false
	}
	col := g.secs[[2]int{cx, cz}]
	if col == nil {
		return false
	}
	s := col[secY]
	if s == nil || s.lit == 0 {
		return false
	}
	*dst = s.cells
	return true
}

// litSectionsInto appends the absolute section ys of column (cx, cz) holding a
// lit cell in ascending order into dst.
func (g *blockLightGrid) litSectionsInto(cx, cz int, dst []int) []int {
	if g.n == 0 {
		return dst
	}
	col := g.secs[[2]int{cx, cz}]
	if len(col) == 0 {
		return dst
	}
	start := len(dst)
	for sy, s := range col {
		if s.lit > 0 {
			dst = append(dst, sy)
		}
	}
	sort.Ints(dst[start:])
	return dst
}

// litSections returns the absolute section ys of column (cx, cz)
// holding a lit cell, ascending.
func (g *blockLightGrid) litSections(cx, cz int) []int {
	return g.litSectionsInto(cx, cz, nil)
}
