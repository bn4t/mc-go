package server

import (
	"bytes"

	"mc-go/internal/worldgen"
)

// An explorer map starts with a water outline. The trade target is a
// decoration on the item, independent of the saved map's pixel array.
func explorerMapData(g *worldgen.Generator, dimension string, target worldgen.BlockPos, scale int32) mapData {
	md := freshMapData(dimension, target[0], target[2], scale, true, true)
	waterBiomes, _ := g.BiomeTag("water_on_map_outlines")
	sample := g.MapBiomeSampler()
	step := int32(1) << scale
	var water [mapColorCount]bool
	// Sample in row order, including the one-pixel border. Biome ties
	// depend on the preceding sample, even when that pixel stays blank.
	for i := range water {
		x := md.centerX + (int32(i%128)-64)*step
		z := md.centerZ + (int32(i/128)-64)*step
		water[i] = waterBiomes[sample(x, 0, z)]
	}
	md.colors = make([]byte, mapColorCount)
	for z := 1; z < 127; z++ {
		offset := int(worldgen.MthSin(float64(z)) * 7)
		for x := 1; x < 127; x++ {
			i := 128*z + x
			neighbors := 0
			for _, delta := range [...]int{-129, -128, -127, -1, 1, 127, 128, 129} {
				if water[i+delta] {
					neighbors++
				}
			}
			switch {
			case !water[i]:
				// Light and dark shores.
				if neighbors > 3 {
					md.colors[i] = 105
				} else if neighbors > 0 {
					md.colors[i] = 107
				}
			case neighbors == 8:
				// Interrupted bands in open water.
				if z%2 == 0 {
					band := ((x + offset) / 8) % 5
					md.colors[i] = 60 + byte(min(band, 4-band))
				}
			case neighbors > 5:
				md.colors[i] = 61
			case neighbors > 1:
				md.colors[i] = 60
			default:
				md.colors[i] = 63
			}
		}
	}
	if bytes.Equal(md.colors, blankMapColors[:]) {
		md.colors = nil
	}
	return md
}
