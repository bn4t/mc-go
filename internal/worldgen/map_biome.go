package worldgen

// MapBiomeSampler samples isolated map columns without generating or
// retaining chunks. Keep the previous climate match local to this scan
// so exact ties see its most recent cell, never another worker's query.
func (g *Generator) MapBiomeSampler() func(x, y, z int32) string {
	var previous *rnode
	lookup := func(qx, qy, qz int32) string {
		if g.Biomes.tree == nil {
			return g.Biomes.Biome(g.RS, nil, qx, qy, qz)
		}
		point := g.RS.sampleClimate(nil, qx, qy, qz)
		previous = g.Biomes.tree.searchFrom(&point, previous)
		return previous.leaf.biome
	}
	return func(x, y, z int32) string { return zoomBiome(g.zoomSeed, x, y, z, lookup) }
}
