package server

import (
	"testing"

	"mc-go/internal/world"
)

type spawnSearchTerrain struct{ chunk *world.BaseChunk }

func (p spawnSearchTerrain) ProvideChunk(int, int) *world.BaseChunk { return p.chunk }

// BenchmarkOverworldSpawnSearch measures an exhausted search over a warm
// 25-column pool. Every column has a full floor covered by source water.
func BenchmarkOverworldSpawnSearch(b *testing.B) {
	s := New("127.0.0.1:0")
	b.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	floor := make([]world.Block, 4096)
	water := world.BlockStateMust("water")
	for i := range 256 {
		floor[i], floor[256+i] = world.Stone, water
	}
	base := &world.BaseChunk{MinY: d.minY, Height: d.height, Sections: make([][]world.Block, d.height/16)}
	base.Sections[0] = floor
	d.w.Stop()
	d.w = world.NewProvided(s.bus, 8, spawnSearchTerrain{chunk: base})
	s.world = d.w
	s.setWorldSpawn(0, d.minY+5, 0)
	s.gameRules["minecraft:respawn_radius"] = "2"
	for x := -1; x <= 0; x++ {
		for z := -1; z <= 0; z++ {
			d.w.BaseChunk(x, z)
		}
	}
	s.playerSpawn(d) // Initialize block predicates before measuring the warm search.
	b.ReportAllocs()
	for b.Loop() {
		if x, y, z := s.playerSpawn(d); x != 0.5 || y != float64(d.minY+2) || z != 0.5 {
			b.Fatalf("fallback = (%g,%g,%g), want (0.5,%d,0.5)", x, y, z, d.minY+2)
		}
	}
}
