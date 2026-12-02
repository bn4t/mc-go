package worldgen

import (
	"runtime"
	"testing"
)

func BenchmarkZoomBiome(b *testing.B) {
	// Block coordinates in a 4-by-4 chunk region spanning zero, with
	// heights spread across the Overworld build range.
	var points [4096][3]int32
	for i := range points {
		points[i] = [3]int32{int32(i%64) - 32, int32(i*73%384) - 64, int32(i/64) - 32}
	}
	seed := obfuscateSeed(12345)
	biomes := [4]string{"plains", "forest", "meadow", "dripstone_caves"}
	quart := func(x, y, z int32) string { return biomes[(x^y^z)&3] }
	b.Run("serial", func(b *testing.B) {
		b.ReportAllocs()
		var index, picked int
		for b.Loop() {
			p := points[index&(len(points)-1)]
			picked += len(zoomBiome(seed, p[0], p[1], p[2], quart))
			index++
		}
		runtime.KeepAlive(picked)
	})
	b.Run("parallel", func(b *testing.B) {
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			var index, picked int
			for pb.Next() {
				p := points[index&(len(points)-1)]
				picked += len(zoomBiome(seed, p[0], p[1], p[2], quart))
				index++
			}
			runtime.KeepAlive(picked)
		})
	})
}
