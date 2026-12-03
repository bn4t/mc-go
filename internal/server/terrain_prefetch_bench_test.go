package server

import (
	"runtime"
	"testing"
)

func BenchmarkTerrainPrefetchWarmHalo(b *testing.B) {
	keys := around(-256, 256, 3)
	source := terrainSource{
		workers: runtime.GOMAXPROCS(0),
		terr:    make(map[[2]int32]*terrainEntry),
		pruned:  make(map[[2]int32]bool),
	}
	// Resident and retired columns cover the entire requested halo.
	for i, key := range keys {
		if i%2 == 0 {
			source.terr[key] = &terrainEntry{}
		} else {
			source.pruned[key] = true
		}
	}
	b.Run("serial", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			source.prefetch(keys)
		}
	})
	b.Run("parallel", func(b *testing.B) {
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				source.prefetch(keys)
			}
		})
	})
}
