package server

import (
	"math"

	"mc-go/internal/world"
	"mc-go/internal/worldgen"
)

// Paint all hands for one map against a common canvas. Copy colors only
// on the first changed pixel. A locked copy, queued packet or in-flight
// save can still own the original slice.
func (s *Server) renderCarriedMap(id int32, md mapData, sessions []*Session) (mapData, mapBounds) {
	c := mapCanvas{mapData: md}
	for _, sess := range sessions {
		view := sess.carriedMaps[id]
		if view.held == 0 || sess.dimName() != md.dimension {
			continue
		}
		x, _, z, _, _, _ := sess.Pos()
		for range view.held {
			view.step++
			c.paint(s, sess.dimension(), x, z, view.step)
		}
	}
	if c.changed.x1 != 0 {
		s.maps.mu.Lock()
		s.maps.publishLocked(id, c.mapData)
		md = s.maps.data[id]
		s.maps.mu.Unlock()
	}
	return md, c.changed
}

type mapCanvas struct {
	mapData
	changed mapBounds
}

func (c *mapCanvas) put(x, z int, color byte) bool {
	i := z*mapSide + x
	if c.colors == nil && color == 0 || c.colors != nil && c.colors[i] == color {
		return false
	}
	if c.changed.x1 == 0 {
		next := make([]byte, mapColorCount)
		copy(next, c.colors)
		c.colors = next
	}
	c.colors[i] = color
	c.changed.include(mapBounds{x, z, x + 1, z + 1})
	return true
}

// A hand visits one column in each group of sixteen on a player frame.
// A change also opens the next column, so new terrain can fill in a single
// sweep. Keep the northern sample for slope even when it falls off the map.
func (c *mapCanvas) paint(s *Server, d *dimension, x, z float64, step uint8) {
	width := 1 << c.scale
	radius := mapSide / width
	ceiling := d.name == dimNether
	if ceiling {
		radius /= 2
	}
	px := int(math.Floor(x-float64(c.centerX)))/width + mapSide/2
	pz := int(math.Floor(z-float64(c.centerZ)))/width + mapSide/2
	left, right := max(0, px-radius+1), min(mapSide, px+radius)
	top, bottom := max(-1, pz-radius-1), min(mapSide, pz+radius)
	if left >= right || top >= bottom {
		return
	}
	ox, oz := int(c.centerX)/width-mapSide/2, int(c.centerZ)/width-mapSide/2
	adjacent := false
	for u := left; u < right; u++ {
		if !adjacent && u&15 != int(step&15) {
			continue
		}
		adjacent = false
		prev := 0.0
		for v := top; v < bottom; v++ {
			du, dv := u-px, v-pz
			dist := du*du + dv*dv
			if dist >= radius*radius && dv >= 0 {
				break
			}
			// Only the first sample immediately north of the paintable disc
			// can affect its shading. Skip the rest of the unused square.
			if dv < 0 && du*du+(dv+1)*(dv+1) >= radius*radius {
				continue
			}
			sample := s.mapSample(d, (ox+u)*width, (oz+v)*width, width, ceiling)
			delta := sample.height - prev
			prev = sample.height
			if v < 0 || dist >= radius*radius || dist > (radius-2)*(radius-2) && (u+v)&1 == 0 {
				continue
			}
			color := sample.shaded(delta, width, (u+v)&1)
			if c.put(u, v, color) {
				adjacent = true
			}
		}
	}
}

type mapSurface struct {
	color  byte
	height float64
	depth  int
}

// In a ceiling dimension the map is noise, independent of the terrain
// above or below the holder. The hash uses signed 32-bit wraparound.
func (s *Server) mapSample(d *dimension, x, z, width int, ceiling bool) mapSurface {
	if ceiling {
		n := int32(x) + int32(z)*231871
		return mapSurface{color: 10 + byte((n*n*31287121+n*11)>>20&1), height: 100}
	}
	if width == 1 {
		col, h, depth := s.mapColumn(d, x, z)
		return mapSurface{col, float64(h), depth}
	}
	// At a tie the first color encountered wins. Count first and rank
	// afterwards, since the leading color can change during the scan.
	var counts [64]uint16
	var order [64]byte
	var used, height, water int
	for dx := 0; dx < width; dx++ {
		for dz := 0; dz < width; dz++ {
			col, h, depth := s.mapColumn(d, x+dx, z+dz)
			if counts[col] == 0 {
				order[used] = col
				used++
			}
			counts[col]++
			height += h
			water += depth
		}
	}
	winner := order[0]
	for _, col := range order[1:used] {
		if counts[col] > counts[winner] {
			winner = col
		}
	}
	area := width * width
	return mapSurface{winner, float64(height) / float64(area), water / area}
}

func (s *Server) mapColumn(d *dimension, x, z int) (byte, int, int) {
	c := s.terrainColumn(d, x, z)
	return c.color, int(c.mapY), int(c.depth)
}

// The terrain height for a map ignores transparent colors. The block at
// the top of a fluid contributes to depth even for a one-block pool.
func columnMapColor(blocks []world.Block, minY int) (byte, int, int) {
	if len(blocks) == 0 {
		return 11, minY, 0
	}
	i := len(blocks) - 1
	for i > 0 && worldgen.MapColor(blocks[i]) == 0 {
		i--
	}
	b := blocks[i]
	color := worldgen.MapColor(b)
	depth := 0
	if i > 0 && worldgen.HasFluid(b) {
		depth = 1
		for j := i - 1; j > 1 && worldgen.HasFluid(blocks[j]); j-- {
			depth++
		}
		if !worldgen.SturdyUp(b) {
			if worldgen.IsLava(b) {
				color = 4
			} else {
				color = 12
			}
		}
	}
	return color, minY + i, depth
}

func (p mapSurface) shaded(rise float64, width, parity int) byte {
	shade := byte(1)
	if p.color == 12 {
		score := float64(float64(p.depth)*.1) + float64(float64(parity)*.2)
		if score < .5 {
			shade = 2
		} else if score > .9 {
			shade = 0
		}
	} else {
		slope := rise*4/float64(width+4) + float64((float64(parity)-.5)*.4)
		if slope > .6 {
			shade = 2
		} else if slope < -.6 {
			shade = 0
		}
	}
	return p.color*4 + shade
}
