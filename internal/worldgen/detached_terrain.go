package worldgen

import "slices"

// DetachedTerrainBatch builds raw unstructured terrain for one bounded
// prerequisite set. Each chunk has private generation state and may be
// generated on a separate worker. Coordinate biome entries are private to
// the batch until the caller accepts the result.
type DetachedTerrainBatch struct {
	source, local *Generator
}

func (g *Generator) NewDetachedTerrainBatch(keys [][2]int32) *DetachedTerrainBatch {
	if g.Structures {
		return nil
	}
	local := &Generator{
		RS: g.RS, Biomes: g.Biomes, zoomSeed: g.zoomSeed, Carve: g.Carve,
		biomeCache: make(map[[2]int32][]string),
	}
	g.mu.Lock()
	for _, key := range keys {
		for dx := int32(-1); dx <= 1; dx++ {
			for dz := int32(-1); dz <= 1; dz++ {
				neighbor := [2]int32{key[0] + dx, key[1] + dz}
				if cells := g.biomeCache[neighbor]; cells != nil {
					local.biomeCache[neighbor] = cells
				}
			}
		}
	}
	g.mu.Unlock()
	return &DetachedTerrainBatch{source: g, local: local}
}

func (b *DetachedTerrainBatch) Terrain(cx, cz int32) *ProtoChunk {
	return b.local.Terrain(cx, cz)
}

// PublishBiomes runs after the workers join and only for raw chunks the
// provider will accept. If another reader warmed different rows in the
// meantime, keep the established generator path for the whole batch.
func (b *DetachedTerrainBatch) PublishBiomes(keys [][2]int32) bool {
	g := b.source
	g.mu.Lock()
	defer g.mu.Unlock()
	for key, cells := range b.local.biomeCache {
		if current := g.biomeCache[key]; current != nil && !slices.Equal(current, cells) {
			return false
		}
	}
	for _, key := range keys {
		if g.biomeCache[key] == nil {
			g.biomeCache[key] = b.local.biomeCache[key]
		}
	}
	return true
}
